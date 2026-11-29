package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/hub"
	"github.com/YukiagoTpf/bonfire/internal/pairing"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Hub chaining, 传火 (docs/architecture.md §11.2, docs/deploy.md §7). On
// the remote hub, `link token` makes a one-time code for a hublink token
// with a scope. On the aggregating hub, `link add` trades it for the token
// and keeps it in a file; the token is never printed. `link list`, `drop`
// and `up` manage the links in config.toml.

const linkUsage = `usage:
  firelink link token <name> -relay
                                   on the remote hub: a code for a personal hub that relays here
  firelink link token <name> -env <machine>[/<env>]... [-all] [-limited]
                                   deprecated: a code that merges this hub's fleet
  firelink link add <name> <code>  on the personal hub: redeem it for the [[links]] entry
  firelink link list               the links and how they go
  firelink link drop <name>        disconnect a link and remove its machines
  firelink link up <name>          bring a dropped link back
`

func linkCmd(args []string) error {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, linkUsage)
		os.Exit(2)
	}
	switch args[0] {
	case "token":
		return linkTokenCmd(args[1:])
	case "add":
		return linkAddCmd(args[1:])
	case "list":
		return linkListCmd(args[1:])
	case "drop":
		return linkOffCmd(args[1:], true)
	case "up":
		return linkOffCmd(args[1:], false)
	}
	fmt.Fprint(os.Stderr, linkUsage)
	os.Exit(2)
	return nil
}

// stringList is a flag given more than once.
type stringList []string

func (l *stringList) String() string     { return strings.Join(*l, ",") }
func (l *stringList) Set(v string) error { *l = append(*l, v); return nil }

// linkTokenCmd makes a one-time code for a hublink token whose scope is
// the machines and environments named (docs/architecture.md §13.2).
func linkTokenCmd(args []string) error {
	var envs stringList
	var all, limited, relay *bool
	cfg, s, pos, err := setup(args, func(fs *flag.FlagSet) {
		fs.Var(&envs, "env", "a machine (by name or id), or <machine>/<env>; again for more")
		all = fs.Bool("all", false, "every machine of this hub, those paired later too")
		limited = fs.Bool("limited", false, "the link may answer and send messages, but not start sessions, take over terminals or forward ports")
		relay = fs.Bool("relay", false, "relay only: CONNECT and attention summary, no environments")
	})
	if err != nil {
		return err
	}
	defer s.Close()
	if *relay && (len(envs) > 0 || *all || *limited) {
		return errors.New("-relay cannot be combined with -env, -all or -limited")
	}
	if len(pos) != 1 || (len(envs) == 0 && !*all && !*relay) {
		return errors.New("usage: firelink link token <name> -relay | -env <machine>[/<env>]... [-all] [-limited]")
	}
	if cfg.URL == "" {
		return errors.New("set url in the config first")
	}
	scope := hub.LinkScope{All: *all, Limited: *limited, Relay: *relay}
	var said []string
	if *relay {
		said = []string{"relay (CONNECT and attention summary only)"}
	} else {
		machines, menvs, err := s.Machines()
		if err != nil {
			return err
		}
		for _, e := range envs {
			name, env, _ := strings.Cut(e, "/")
			m, err := findMachine(machines, name)
			if err != nil {
				return err
			}
			if env == "" {
				scope.Envs = append(scope.Envs, m.MachineId)
				said = append(said, m.Name+" (all of its environments)")
				continue
			}
			known := false
			for _, me := range menvs {
				known = known || (me.MachineId == m.MachineId && me.EnvId == env)
			}
			if !known {
				fmt.Fprintf(os.Stderr, "note: %s has no environment %q yet\n", m.Name, env)
			}
			scope.Envs = append(scope.Envs, m.MachineId+"/"+env)
			said = append(said, m.Name+"/"+env)
		}
		if *all {
			said = append([]string{"every machine"}, said...)
		}
	}
	if _, _, err := s.Init(""); err != nil {
		return err
	}
	code, err := s.CreateScopedPairCode(pb.DeviceRole_DEVICE_ROLE_HUBLINK, pos[0], scope.String(), pairCodeTTL)
	if err != nil {
		return err
	}
	role := "an owner"
	if *limited {
		role = "a limited"
	}
	fmt.Printf("Hub link code for %q, valid for %v and once.\nIt reaches: %s; as %s device.\n\n", pos[0], pairCodeTTL, strings.Join(said, ", "), role)
	where := "aggregating hub"
	if *relay {
		where = "personal hub"
	}
	fmt.Printf("On the %s, add to its config.toml:\n\n  [[links]]\n  name = %q\n  url = %q\n", where, pos[0], cfg.URL)
	if *relay {
		fmt.Printf("  relay = true\n")
	}
	if cfg.TLS.Mode == "self" {
		c, err := selfCert(cfg)
		if err != nil {
			return err
		}
		fmt.Printf("  pin = %q\n", c.Pin())
	}
	fmt.Printf("\n(through tailcat: transport = \"tailcat\" and tailcat_address_file instead of url, docs/deploy.md §7)\n\nthen run there, within %v:\n\n  firelink link add %s %s\n\n", pairCodeTTL, pos[0], code)
	fmt.Println("`firelink revoke <device id>` here cuts the link; `firelink devices` lists it.")
	return nil
}

// findMachine finds one of the hub's own machines by id or name.
func findMachine(ms []*pb.Machine, q string) (*pb.Machine, error) {
	var hits []*pb.Machine
	for _, m := range ms {
		if m.HubId == "" && (m.MachineId == q || strings.EqualFold(m.Name, q)) {
			hits = append(hits, m)
		}
	}
	switch len(hits) {
	case 1:
		return hits[0], nil
	case 0:
		return nil, fmt.Errorf("no machine %q on this hub (see firelink devices)", q)
	}
	return nil, fmt.Errorf("several machines are called %q; use the id", q)
}

// linkAddCmd redeems a code from the remote hub for a [[links]] entry and
// keeps the token in its file.
func linkAddCmd(args []string) error {
	cfg, s, pos, err := setup(args, nil)
	if err != nil {
		return err
	}
	defer s.Close()
	if len(pos) != 2 {
		return errors.New("usage: firelink link add <name> <code>")
	}
	l, err := cfg.link(pos[0])
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	base := l.URL
	if l.Transport == "tailcat" {
		log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
		addr, stop, err := hub.OpenTailcat(ctx, *l.hub().Tailcat, log)
		if err != nil {
			return err
		}
		defer stop()
		base = "https://" + addr
	}
	resp, err := pairing.Redeem(ctx, base, pos[1], "firelink", l.Pin)
	if err != nil {
		return err
	}
	if resp.Role != pairing.RoleName(pb.DeviceRole_DEVICE_ROLE_HUBLINK) {
		return fmt.Errorf("that code is for a %s, not a hub link; make one with `firelink link token` on the remote hub", resp.Role)
	}
	if resp.HubID == "" {
		return errors.New("unexpected reply from the remote hub")
	}
	if err := os.MkdirAll(filepath.Dir(l.TokenFile), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(l.TokenFile, []byte(resp.Token+"\n"), 0o600); err != nil {
		return err
	}
	if err := s.SetLinkRemote(l.Name, resp.HubID, resp.HubName); err != nil {
		return err
	}
	fmt.Printf("Linked %q to hub %s (%s); the token is in %s.\n", l.Name, resp.HubName, resp.HubID, l.TokenFile)
	fmt.Println("A running firelink picks it up within a minute; restart it if this [[links]] entry is new.")
	return nil
}

func linkListCmd(args []string) error {
	cfg, s, _, err := setup(args, nil)
	if err != nil {
		return err
	}
	defer s.Close()
	rows, err := s.Links()
	if err != nil {
		return err
	}
	byName := map[string]hub.LinkRow{}
	for _, r := range rows {
		byName[r.Name] = r
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tTRANSPORT\tREMOTE HUB\tRELAY\tWAITING\tSTATE\tSINCE\tERROR")
	listed := map[string]bool{}
	for _, l := range cfg.Links {
		listed[l.Name] = true
		r := byName[l.Name]
		state := r.Status
		switch {
		case r.Off:
			state = hub.LinkDropped
		case state == "":
			if _, err := os.Stat(l.TokenFile); err != nil {
				state = hub.LinkNoToken
			} else {
				state = "not started"
			}
		}
		relay, waiting := "", ""
		if l.Relay {
			relay = "yes"
		}
		if l.Relay || r.Waiting > 0 {
			waiting = strconv.FormatUint(uint64(r.Waiting), 10)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", l.Name, l.Transport, remoteName(r), relay, waiting, state, since(r), r.Error)
	}
	var gone []string
	for name := range byName {
		if !listed[name] {
			gone = append(gone, name)
		}
	}
	sort.Strings(gone)
	for _, name := range gone {
		r := byName[name]
		waiting := ""
		if r.Waiting > 0 {
			waiting = strconv.FormatUint(uint64(r.Waiting), 10)
		}
		fmt.Fprintf(w, "%s\t-\t%s\t\t%s\tnot in config\t\t\n", name, remoteName(r), waiting)
	}
	return w.Flush()
}

func remoteName(r hub.LinkRow) string {
	if r.RemoteID == "" {
		return "-"
	}
	return fmt.Sprintf("%s (%s)", r.RemoteName, r.RemoteID)
}

func since(r hub.LinkRow) string {
	if r.Since.UnixMilli() <= 0 {
		return ""
	}
	return r.Since.Format(time.DateTime)
}

// linkOffCmd drops a link or brings it back; a running hub follows
// within seconds.
func linkOffCmd(args []string, off bool) error {
	cfg, s, pos, err := setup(args, nil)
	if err != nil {
		return err
	}
	defer s.Close()
	if len(pos) != 1 {
		return errors.New("usage: firelink link drop|up <name>")
	}
	if _, err := cfg.link(pos[0]); err != nil {
		return err
	}
	if err := s.SetLinkOff(pos[0], off); err != nil {
		return err
	}
	if off {
		fmt.Println("dropped; a running hub disconnects within seconds and removes the remote hub's machines")
	} else {
		fmt.Println("back on; a running hub connects within seconds")
	}
	return nil
}
