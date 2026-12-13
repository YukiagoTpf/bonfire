package main

// The command-line client: pairing, and a debug client for the hub
// (docs/architecture.md §16, M0).

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/certpin"
	"github.com/YukiagoTpf/bonfire/internal/client"
	"github.com/YukiagoTpf/bonfire/internal/daemon"
	"github.com/YukiagoTpf/bonfire/internal/danger"
	"github.com/YukiagoTpf/bonfire/internal/pairing"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const clientUsage = `client commands (after "bonfire kindle -device"):
  bonfire plugins <command> ...                   manage machine plugins (owner)
  bonfire fleet [-watch]                          machines, sessions and open cards
  bonfire watch <session>                         follow a session's turns and items
  bonfire send [-file path]... <session> <text...> type a message, with files
    [-delivery steer|after_turn|now_if_idle]       when a busy agent gets it
  bonfire answer <card> <answer...>               answer a card (see below)
  bonfire keys <session> <key...>                 press keys: esc, enter, up, ctrl+c, ...
  bonfire interrupt <session>
  bonfire end [-close] <session>                  end a session (-close: its pane too)
  bonfire screen <session> [-lines N]
  bonfire term <session> [-control] [-force]      show the terminal; Ctrl-] quits
  bonfire launchers <machine>[/<env>]
  bonfire models <machine>[/<env>] <launcher>    models a new session may start with
  bonfire start [-model m] [-effort e] [-mode p] <machine>[/<env>] <launcher> <dir> [prompt...]
  bonfire keeper [-machine m] [-dir d] <project> <text...>  tell a project's Keeper; starts one if none

<session> is a session id, a prefix of the agent's session id, or part of
the title. Answers: a question takes one label (or free text) per question;
a plan "approve [auto|accept-edits|default|bypass]" or "reject <feedback>";
a permission "allow", "session", "always" or "deny [reason]"; a terminal dialog the
option number, plus text for a type-in option. "handback" leaves any card
to the computer.
`

func clientPath(home string) string { return filepath.Join(home, "client.json") }

// kindleCmd pairs this machine (or, with -device, this CLI) with a hub.
func kindleCmd(args []string) error {
	fs := flag.NewFlagSet("kindle", flag.ContinueOnError)
	device := fs.Bool("device", false, "pair the command-line client instead of the machine")
	pin := fs.String("pin", "", "the certificate pin of a self-signed hub, as firelink kindle prints it")
	pos, err := parseArgs(fs, args)
	if err != nil || len(pos) != 2 || strings.TrimSpace(pos[1]) == "" {
		return errors.New("usage: bonfire kindle [-device] [-pin sha256:…] <hub url> <code>")
	}
	if *pin != "" && !certpin.Valid(*pin) {
		return errors.New("-pin is not a pin like sha256:<64 hex digits>")
	}
	hubURL, err := pairing.NormalizeURL(pos[0])
	if err != nil {
		return err
	}
	home, err := daemon.Home()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	r, err := pairing.Redeem(ctx, hubURL, pos[1], runtime.GOOS, *pin)
	if err != nil {
		return err
	}
	if *device {
		if r.Role == "machine" {
			return errors.New("this is a machine code; run it without -device")
		}
		path := clientPath(home)
		if err := client.SaveCredentials(path, &client.Credentials{
			HubURL: hubURL, HubID: r.HubID, HubName: r.HubName, DeviceID: r.DeviceID, Role: r.Role, Token: r.Token, Pin: *pin,
		}); err != nil {
			return err
		}
		fmt.Printf("Paired the command-line client with %s (%s) as %s. Try: bonfire fleet\n", r.HubName, r.HubID, r.Role)
		return nil
	}
	if r.Role != "machine" {
		return errors.New("this is a device code; add -device to pair the command-line client")
	}
	path := daemon.CredentialsPath(home)
	if err := daemon.SaveCredentials(path, &daemon.Credentials{HubURL: hubURL, HubID: r.HubID, MachineID: r.DeviceID, Token: r.Token, Pin: *pin}); err != nil {
		return err
	}
	fmt.Printf("Paired this machine with %s (%s) as %s. Restart the daemon to connect.\n", r.HubName, r.HubID, r.DeviceID)
	return nil
}

// parseArgs parses flags that may come before or after positional args.
func parseArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	fs.SetOutput(os.Stderr)
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return pos, nil
		}
		pos, args = append(pos, args[0]), args[1:]
	}
}

// connect dials the hub with the client's credentials.
func connect(ctx context.Context) (*client.Client, error) {
	return connectClient(ctx, false)
}

func connectClient(ctx context.Context, secure bool) (*client.Client, error) {
	home, err := daemon.Home()
	if err != nil {
		return nil, err
	}
	creds, err := client.LoadCredentials(clientPath(home))
	if errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("not paired; run `firelink kindle device <name>` on the hub, then `bonfire kindle -device <hub url> <code>`")
	}
	if err != nil {
		return nil, err
	}
	if secure {
		return client.DialSecure(ctx, creds)
	}
	return client.Dial(ctx, creds)
}

// clientCmd runs one client command.
func clientCmd(name string, args []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	c, err := connect(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	fleet, err := c.LoadFleet(ctx)
	if err != nil {
		return err
	}
	switch name {
	case "fleet":
		return fleetCmd(ctx, c, fleet, args)
	case "watch":
		return watchCmd(ctx, c, fleet, args)
	case "send":
		return sendCmd(ctx, c, fleet, args)
	case "answer":
		return answerCmd(ctx, c, fleet, args)
	case "keys", "interrupt":
		return keysCmd(ctx, c, fleet, name, args)
	case "end":
		return endCmd(ctx, c, fleet, args)
	case "screen":
		return screenCmd(ctx, c, fleet, args)
	case "term":
		return termCmd(ctx, c, fleet, args)
	case "launchers":
		return launchersCmd(ctx, c, fleet, args)
	case "models":
		return modelsCmd(ctx, c, fleet, args)
	case "start":
		return startCmd(ctx, c, fleet, args)
	case "keeper":
		return keeperCmd(ctx, c, fleet, args)
	}
	return fmt.Errorf("unknown command %q", name)
}

func call(ctx context.Context, c *client.Client, body *pb.Envelope) (*pb.Envelope, error) {
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	return c.Call(ctx, body)
}

func enumName(s fmt.Stringer, prefix string) string {
	return strings.ToLower(strings.TrimPrefix(s.String(), prefix))
}

func short(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// --- fleet

func fleetCmd(ctx context.Context, c *client.Client, f *client.Fleet, args []string) error {
	fs := flag.NewFlagSet("fleet", flag.ContinueOnError)
	watch := fs.Bool("watch", false, "keep printing changes")
	if _, err := parseArgs(fs, args); err != nil {
		return err
	}
	printFleet(f)
	if !*watch {
		return nil
	}
	for {
		select {
		case ev := <-c.Events():
			if u := ev.GetFleetUpdate(); u != nil {
				f.Apply(u)
				printUpdate(u)
			}
		case <-ctx.Done():
			return nil
		case <-c.Done():
			return errors.New("connection closed")
		}
	}
}

func printFleet(f *client.Fleet) {
	var machines []*pb.Machine
	for _, m := range f.Machines {
		machines = append(machines, m)
	}
	sort.Slice(machines, func(i, j int) bool { return machines[i].Name < machines[j].Name })
	for _, m := range machines {
		online := "offline"
		if m.Online {
			online = "online"
		}
		build := ""
		if m.DaemonBuild > 0 {
			build = fmt.Sprintf(" (build %d)", m.DaemonBuild)
		}
		if m.LatestBuild > m.DaemonBuild && m.DaemonBuild > 0 {
			build += fmt.Sprintf(", build %d on the hub", m.LatestBuild)
		}
		fmt.Printf("%s  %s  %s  %s/%s  bonfire %s%s\n", m.Name, m.MachineId, online, m.Os, m.Arch, m.DaemonVersion, build)
		for _, e := range f.Envs {
			if e.MachineId == m.MachineId {
				fmt.Printf("  env %s: %s\n", e.EnvId, enumName(e.Status, "ENV_STATUS_"))
			}
		}
		var sessions []*pb.SessionSummary
		for _, s := range f.Sessions {
			if s.Ref.MachineId == m.MachineId {
				sessions = append(sessions, s)
			}
		}
		sort.Slice(sessions, func(i, j int) bool { return sessions[i].UpdatedAtMs > sessions[j].UpdatedAtMs })
		for _, s := range sessions {
			fmt.Println("  " + sessionLine(s))
		}
	}
	var cards []*pb.Interaction
	for _, ix := range f.Interactions {
		if ix.State == pb.InteractionState_INTERACTION_STATE_PENDING {
			cards = append(cards, ix)
		}
	}
	if len(cards) > 0 {
		fmt.Println("\nOpen cards:")
		for _, ix := range cards {
			printCard(ix)
		}
	}
}

func sessionLine(s *pb.SessionSummary) string {
	line := fmt.Sprintf("%-9s %-9s %s/%s  %q", enumName(s.State, "SESSION_STATE_"), enumName(s.HostStatus, "HOST_STATUS_"),
		s.Ref.EnvId, short(s.Ref.SessionId, 20), short(s.Title, 40))
	if s.Emoji != "" {
		line += "  " + s.Emoji
	}
	if s.PendingInteractions > 0 {
		line += fmt.Sprintf("  [%d card(s)]", s.PendingInteractions)
	}
	if !s.HooksAttached {
		line += "  (no hooks)"
	}
	if s.Role != pb.SessionRole_SESSION_ROLE_UNSPECIFIED {
		line += "  [" + enumName(s.Role, "SESSION_ROLE_") + "]"
	}
	if s.Attention != pb.Attention_ATTENTION_UNSPECIFIED {
		line += "  <" + enumName(s.Attention, "ATTENTION_") + ">"
	}
	if b := s.Brief; b.GetGoal() != "" || b.GetNow() != "" {
		line += "\n            brief: " + short(b.GetGoal(), 30) + " — " + short(b.GetNow(), 60)
	}
	if s.LastText != "" {
		line += "\n            " + short(s.LastText, 100)
	}
	return line
}

func printUpdate(u *pb.FleetUpdate) {
	ts := time.Now().Format("15:04:05")
	for _, m := range u.Machines {
		fmt.Printf("%s machine %s online=%v\n", ts, m.Name, m.Online)
	}
	for _, s := range u.Sessions {
		fmt.Printf("%s %s\n", ts, sessionLine(s))
	}
	for _, ix := range u.Interactions {
		fmt.Printf("%s card %s %s\n", ts, ix.Id, enumName(ix.State, "INTERACTION_STATE_"))
		if ix.State == pb.InteractionState_INTERACTION_STATE_PENDING {
			printCard(ix)
		}
	}
	for _, d := range u.Deleted {
		fmt.Printf("%s deleted %s %s\n", ts, d.Kind, d.Key)
	}
}

func printCard(ix *pb.Interaction) {
	fmt.Printf("  %s  %s  session %s\n", ix.Id, cardKind(ix), short(ix.Session.GetSessionId(), 24))
	switch c := ix.Content.(type) {
	case *pb.Interaction_Question:
		for i, q := range c.Question.Questions {
			var opts []string
			for _, o := range q.Options {
				opts = append(opts, o.Label)
			}
			multi := ""
			if q.MultiSelect {
				multi = " (several, comma-separated)"
			}
			fmt.Printf("    %d. %s%s\n       %s\n", i+1, q.Question, multi, strings.Join(opts, " / "))
		}
	case *pb.Interaction_Plan:
		fmt.Printf("    plan:\n%s\n", indent(short(c.Plan.PlanMarkdown, 600), "      "))
	case *pb.Interaction_Permission:
		fmt.Printf("    %s: %s\n", c.Permission.ToolName, short(c.Permission.Summary, 120))
		if c.Permission.Reason != "" {
			fmt.Printf("    %s\n", short(c.Permission.Reason, 200))
		}
		for _, g := range c.Permission.Grants {
			fmt.Printf("      %s: %s\n", strings.ToLower(strings.TrimPrefix(g.Scope.String(), "PERMISSION_SCOPE_")), g.Note)
		}
	case *pb.Interaction_Dialog:
		d := c.Dialog
		if d.Header != "" {
			fmt.Printf("    %s\n", d.Header)
		}
		fmt.Printf("    %s\n", d.Question)
		if d.Detail != "" {
			fmt.Println(indent(short(d.Detail, 400), "    "))
		}
		for _, o := range d.Options {
			fmt.Printf("      %s. %s\n", o.Key, o.Label)
		}
	}
}

func cardKind(ix *pb.Interaction) string {
	switch ix.Content.(type) {
	case *pb.Interaction_Question:
		return "question"
	case *pb.Interaction_Plan:
		return "plan"
	case *pb.Interaction_Permission:
		return "permission"
	case *pb.Interaction_Dialog:
		return "dialog"
	}
	return "card"
}

func indent(s, pre string) string {
	return pre + strings.ReplaceAll(s, "\n", "\n"+pre)
}

// --- watch

func watchCmd(ctx context.Context, c *client.Client, f *client.Fleet, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: bonfire watch <session>")
	}
	s, err := f.FindSession(args[0])
	if err != nil {
		return err
	}
	key := client.Key(s.Ref)
	fmt.Printf("watching %s  %q  (Ctrl-C to stop)\n", key, s.Title)
	if err := c.Subscribe(ctx, "session/"+key, 0, ""); err != nil {
		return err
	}
	lastState := s.State
	watch := watchItems{print: printItem}
	defer watch.flush()
	for {
		select {
		case ev := <-c.Events():
			switch {
			case ev.GetSessionSnapshot() != nil:
				watch.calls = nil // a rewritten transcript has its own sequence space
				snap := ev.GetSessionSnapshot()
				for _, t := range snap.Turns {
					printTurn(t)
				}
				fmt.Printf("── %d items so far\n", snap.ToSeq)
			case ev.GetSessionItems() != nil:
				for _, it := range ev.GetSessionItems().Items {
					watch.add(it)
				}
			case ev.GetTurnUpdate() != nil:
				for _, t := range ev.GetTurnUpdate().Turns {
					if t.State != pb.TurnState_TURN_STATE_RUNNING {
						fmt.Printf("── turn %s %s · %s\n", t.TurnId, enumName(t.State, "TURN_STATE_"), stats(t))
					}
				}
			case ev.GetLiveTail() != nil:
				// The end is what is being written.
				if r := []rune(strings.Join(strings.Fields(ev.GetLiveTail().Text), " ")); len(r) > 0 {
					fmt.Printf("── writing (%d chars) …%s\n", len(r), string(r[max(0, len(r)-60):]))
				} else {
					fmt.Println("── writing: done")
				}
			case ev.GetFleetUpdate() != nil:
				u := ev.GetFleetUpdate()
				f.Apply(u)
				for _, ix := range u.Interactions {
					if client.Key(ix.Session) != key {
						continue
					}
					fmt.Printf("── card %s %s\n", ix.Id, enumName(ix.State, "INTERACTION_STATE_"))
					if ix.State == pb.InteractionState_INTERACTION_STATE_PENDING {
						printCard(ix)
					}
				}
				for _, ss := range u.Sessions {
					if client.Key(ss.Ref) == key && ss.State != lastState {
						lastState = ss.State
						fmt.Printf("── %s\n", enumName(ss.State, "SESSION_STATE_"))
					}
				}
			}
		case <-ctx.Done():
			return nil
		case <-c.Done():
			return errors.New("connection closed")
		}
	}
}

// watchItems holds running calls until their metadata is final. The watch
// output is append-only, so it cannot revise a row that was already printed.
type watchItems struct {
	print func(*pb.Item)
	calls map[string]*pb.Item
}

func (w *watchItems) add(it *pb.Item) {
	if it.TurnStart || it.TurnEnd {
		w.flush()
	}
	if id := it.ToolUseId; id != "" {
		switch it.Kind {
		case pb.ItemKind_ITEM_KIND_TOOL_USE:
			if first := w.calls[id]; first != nil {
				w.calls[id] = protocol.MergeToolItem(first, it)
			} else {
				if w.calls == nil {
					w.calls = make(map[string]*pb.Item)
				}
				w.calls[id] = it
			}
			return
		case pb.ItemKind_ITEM_KIND_TOOL_RESULT:
			if call := w.calls[id]; call != nil {
				w.print(protocol.MergeToolItem(call, it))
				delete(w.calls, id)
			}
		}
	}
	w.print(it)
}

func (w *watchItems) flush() {
	var calls []*pb.Item
	for _, call := range w.calls {
		calls = append(calls, call)
	}
	slices.SortFunc(calls, func(a, b *pb.Item) int { return cmp.Compare(a.Seq, b.Seq) })
	for _, call := range calls {
		w.print(call)
	}
	clear(w.calls)
}

func stats(t *pb.Turn) string {
	return fmt.Sprintf("tools %d · thinking %d · %s", t.Stats.GetTools(), t.Stats.GetThinking(), time.Duration(t.Stats.GetDurationMs())*time.Millisecond)
}

func printTurn(t *pb.Turn) {
	fmt.Printf("── turn %s %s · %s\n", t.TurnId, enumName(t.State, "TURN_STATE_"), stats(t))
	if t.Prompt != "" {
		fmt.Printf("> %s\n", short(t.Prompt, 200))
	}
	for _, st := range t.Steps {
		if st.Kind == pb.StepKind_STEP_KIND_TOOLS {
			fmt.Printf("  [%d tool call(s): %s]\n", st.Count, st.Label)
		}
	}
	if t.Answer != "" {
		fmt.Printf("  %s\n", short(t.Answer, 300))
	}
}

func printItem(it *pb.Item) {
	kind := enumName(it.Kind, "ITEM_KIND_")
	text := it.Text
	switch it.Kind {
	case pb.ItemKind_ITEM_KIND_TOOL_USE:
		text = strings.TrimSpace(it.ToolName + " " + cmp.Or(it.ToolSummary, it.FilePath, it.ToolInput))
		if it.ToolKind != pb.ToolKind_TOOL_KIND_UNSPECIFIED {
			text = "[" + enumName(it.ToolKind, "TOOL_KIND_") + "] " + text
		}
		if it.FilePath != "" && !strings.Contains(text, it.FilePath) {
			text += " (" + it.FilePath + ")"
		}
	case pb.ItemKind_ITEM_KIND_NOTICE:
		text = it.NoticeKind + ": " + it.Text
	case pb.ItemKind_ITEM_KIND_MARKER:
		if it.TurnEnd {
			text = "end of turn"
		}
	}
	marks := ""
	if it.TurnStart {
		marks = " >"
	}
	fmt.Printf("%5d %-11s %-9s%s %s\n", it.Seq, kind, enumName(it.Role, "ROLE_"), marks, short(text, 120))
	if it.Kind == pb.ItemKind_ITEM_KIND_TOOL_USE && it.Diff != "" {
		for line := range strings.Lines(it.Diff) {
			fmt.Printf("      %s\n", strings.TrimSuffix(line, "\n"))
		}
	}
}

// --- actions

func sessionArg(f *client.Fleet, q string) (*pb.SessionRef, error) {
	s, err := f.FindSession(q)
	if err != nil {
		return nil, err
	}
	return s.Ref, nil
}

// fileList collects repeated -file flags.
type fileList []string

func (l *fileList) String() string     { return strings.Join(*l, ",") }
func (l *fileList) Set(v string) error { *l = append(*l, v); return nil }

func sendCmd(ctx context.Context, c *client.Client, f *client.Fleet, args []string) error {
	fs := flag.NewFlagSet("send", flag.ContinueOnError)
	var files fileList
	fs.Var(&files, "file", "send a file with the message (repeatable)")
	delivery := fs.String("delivery", "", "when a busy agent gets it: after_turn (the default), steer, now_if_idle")
	pos, err := parseArgs(fs, args)
	if err != nil || len(pos) < 1 || (len(pos) < 2 && len(files) == 0) {
		return errors.New("usage: bonfire send [-file path]... [-delivery after_turn|steer|now_if_idle] <session> <text...>")
	}
	switch *delivery {
	case "", "after_turn", "steer", "now_if_idle":
	default:
		return fmt.Errorf("-delivery %q: want after_turn, steer or now_if_idle", *delivery)
	}
	ref, err := sessionArg(f, pos[0])
	if err != nil {
		return err
	}
	var atts []*pb.Attachment
	for _, p := range files {
		a, err := uploadFile(ctx, ref, p)
		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		atts = append(atts, a)
	}
	msg := &pb.SendMessage{Session: ref, Text: strings.Join(pos[1:], " "), ClientMsgId: uuid(), Attachments: atts, Delivery: *delivery}
	reply, err := call(ctx, c, &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: msg}})
	if err != nil {
		var pe *protocol.Error
		if errors.As(err, &pe) && pe.Msg.GetRefusal() != nil {
			r := pe.Msg.GetRefusal()
			if r.Delivery == pb.Delivery_DELIVERY_UNKNOWN {
				return errors.New(protocol.UnconfirmedSend(r.Refusal))
			}
			out := "not sent: " + enumName(r.Refusal, "REFUSAL_")
			if r.Draft != "" {
				out += fmt.Sprintf(" (the input box holds %q)", r.Draft)
			}
			return errors.New(out)
		}
		return err
	}
	fmt.Println("delivery:", enumName(reply.GetSendResult().GetDelivery(), "DELIVERY_"))
	return nil
}

// uploadFile sends a file to the hub for a session (POST /v1/uploads); the
// hub puts it on the session's machine.
func uploadFile(ctx context.Context, ref *pb.SessionRef, path string) (*pb.Attachment, error) {
	home, err := daemon.Home()
	if err != nil {
		return nil, err
	}
	creds, err := client.LoadCredentials(clientPath(home))
	if err != nil {
		return nil, err
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	ctype := mime.TypeByExtension(strings.ToLower(filepath.Ext(path)))
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	q := url.Values{"session": {ref.MachineId + "/" + ref.EnvId + "/" + ref.SessionId}, "name": {filepath.Base(path)}}
	uctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	req, _ := http.NewRequestWithContext(uctx, "POST", creds.HubURL+"/v1/uploads?"+q.Encode(), file)
	req.Header.Set("Authorization", "Bonfire "+creds.Token)
	req.Header.Set("Content-Type", ctype)
	var out struct {
		BlobID string `json:"blob_id"`
		Name   string `json:"name"`
		Mime   string `json:"mime"`
		Size   uint64 `json:"size"`
	}
	if err := doJSON(certpin.Client(creds.Pin), req, http.StatusCreated, &out); err != nil {
		return nil, err
	}
	return &pb.Attachment{BlobId: out.BlobID, Name: out.Name, Mime: out.Mime, Size: out.Size}, nil
}

func keysCmd(ctx context.Context, c *client.Client, f *client.Fleet, name string, args []string) error {
	if len(args) < 1 || (name == "keys" && len(args) < 2) {
		return fmt.Errorf("usage: bonfire %s <session> [key...]", name)
	}
	ref, err := sessionArg(f, args[0])
	if err != nil {
		return err
	}
	body := &pb.Envelope{Body: &pb.Envelope_Interrupt{Interrupt: &pb.Interrupt{Session: ref}}}
	if name == "keys" {
		body = &pb.Envelope{Body: &pb.Envelope_SendKeys{SendKeys: &pb.SendKeys{Session: ref, Keys: args[1:]}}}
	}
	_, err = call(ctx, c, body)
	return err
}

// endCmd ends a session as the apps do (docs/protocol.md EndSession): the
// agent is asked to exit; a headless session's process ends with it.
func endCmd(ctx context.Context, c *client.Client, f *client.Fleet, args []string) error {
	fs := flag.NewFlagSet("end", flag.ContinueOnError)
	closePane := fs.Bool("close", false, "close the session's pane too")
	pos, err := parseArgs(fs, args)
	if err != nil || len(pos) != 1 {
		return errors.New("usage: bonfire end [-close] <session>")
	}
	ref, err := sessionArg(f, pos[0])
	if err != nil {
		return err
	}
	_, err = call(ctx, c, &pb.Envelope{Body: &pb.Envelope_EndSession{EndSession: &pb.EndSession{Session: ref, ClosePane: *closePane}}})
	return err
}

func screenCmd(ctx context.Context, c *client.Client, f *client.Fleet, args []string) error {
	fs := flag.NewFlagSet("screen", flag.ContinueOnError)
	lines := fs.Uint("lines", 0, "how many lines (0: the visible screen)")
	pos, err := parseArgs(fs, args)
	if err != nil || len(pos) != 1 {
		return errors.New("usage: bonfire screen <session> [-lines N]")
	}
	ref, err := sessionArg(f, pos[0])
	if err != nil {
		return err
	}
	reply, err := call(ctx, c, &pb.Envelope{Body: &pb.Envelope_ReadScreen{ReadScreen: &pb.ReadScreen{Session: ref, Lines: uint32(*lines)}}})
	if err != nil {
		return err
	}
	fmt.Print(reply.GetScreen().GetText())
	return nil
}

func launchersCmd(ctx context.Context, c *client.Client, f *client.Fleet, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: bonfire launchers <machine>[/<env>]")
	}
	m, env, err := machineEnv(f, args[0])
	if err != nil {
		return err
	}
	reply, err := call(ctx, c, &pb.Envelope{Body: &pb.Envelope_ListLaunchers{ListLaunchers: &pb.ListLaunchers{MachineId: m.MachineId, EnvId: env}}})
	if err != nil {
		return err
	}
	for _, l := range reply.GetLauncherList().GetLaunchers() {
		fmt.Printf("%-12s %-8s %s\n", l.Name, l.Agent, l.Description)
	}
	return nil
}

// machineEnv reads "<machine>[/<env>]"; the environment defaults to the
// machine's own ("native"), e.g. my-pc/wsl:Ubuntu for its WSL.
func machineEnv(f *client.Fleet, arg string) (*pb.Machine, string, error) {
	name, env, ok := strings.Cut(arg, "/")
	if !ok {
		env = "native"
	}
	m, err := f.FindMachine(name)
	return m, env, err
}

// modelsCmd lists what a new session with a launcher may start with.
func modelsCmd(ctx context.Context, c *client.Client, f *client.Fleet, args []string) error {
	if len(args) != 2 {
		return errors.New("usage: bonfire models <machine>[/<env>] <launcher>")
	}
	m, env, err := machineEnv(f, args[0])
	if err != nil {
		return err
	}
	reply, err := call(ctx, c, &pb.Envelope{Body: &pb.Envelope_ListModels{ListModels: &pb.ListModels{MachineId: m.MachineId, EnvId: env, Launcher: args[1]}}})
	if err != nil {
		return err
	}
	for _, o := range reply.GetModelList().GetModels() {
		fmt.Printf("%-32s %-28s %s\n", o.Label, o.Description, strings.Join(o.Efforts, " "))
	}
	return nil
}

func startCmd(ctx context.Context, c *client.Client, f *client.Fleet, args []string) error {
	fs := flag.NewFlagSet("start", flag.ContinueOnError)
	requestID := fs.String("request-id", uuid(), "reuse this id when retrying")
	model := fs.String("model", "", "the model, for this session only (see `bonfire models`)")
	effort := fs.String("effort", "", "the thinking effort, in the agent's words")
	mode := fs.String("mode", "", "the permission mode, in the agent's words (Codex: <approval>:<sandbox>)")
	args, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(args) < 3 {
		return errors.New("usage: bonfire start [-model m] [-effort e] [-mode p] <machine>[/<env>] <launcher> <dir> [prompt...]")
	}
	m, env, err := machineEnv(f, args[0])
	if err != nil {
		return err
	}
	reply, err := call(ctx, c, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
		RequestId: *requestID, MachineId: m.MachineId, EnvId: env, Launcher: args[1], Cwd: args[2], Prompt: strings.Join(args[3:], " "),
		Model: *model, Effort: *effort, PermissionMode: *mode,
	}}})
	if err != nil {
		return err
	}
	s := reply.GetSessionSummary()
	if s.GetRef().GetSessionId() == "" {
		fmt.Printf("started %s in pane %s; the session shows up in `bonfire fleet` once the agent is running\n", s.Agent, s.PaneId)
		return nil
	}
	if s.PaneId == "" {
		// Headless runtime sessions have no pane.
		fmt.Printf("started %s\n", client.Key(s.Ref))
		return nil
	}
	fmt.Printf("started %s in pane %s\n", client.Key(s.Ref), s.PaneId)
	return nil
}

// keeperCmd tells a project's keeper something (AskKeeper); the hub starts
// one when the project has none (docs/architecture.md §5.8).
func keeperCmd(ctx context.Context, c *client.Client, f *client.Fleet, args []string) error {
	fs := flag.NewFlagSet("keeper", flag.ContinueOnError)
	requestID := fs.String("request-id", uuid(), "reuse this id when retrying")
	on := fs.String("machine", "", "where to start a new keeper: <machine>[/<env>]; default: where the project was last used")
	dir := fs.String("dir", "", "the directory for a new keeper; default: the project's last one")
	args, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(args) < 2 {
		return errors.New("usage: bonfire keeper [-machine m] [-dir d] <project> <text...>")
	}
	ask := &pb.AskKeeper{RequestId: *requestID, Project: args[0], Cwd: *dir, Text: strings.Join(args[1:], " ")}
	if *on != "" {
		m, env, err := machineEnv(f, *on)
		if err != nil {
			return err
		}
		ask.MachineId, ask.EnvId = m.MachineId, env
	}
	reply, err := call(ctx, c, &pb.Envelope{Body: &pb.Envelope_AskKeeper{AskKeeper: ask}})
	if err != nil {
		return err
	}
	r := reply.GetKeeperReply()
	if r.GetStarted() {
		fmt.Printf("started %s Keeper (%s) and told it\n", args[0], client.Key(r.GetKeeper().GetRef()))
		return nil
	}
	fmt.Printf("told %s Keeper (%s)\n", args[0], client.Key(r.GetKeeper().GetRef()))
	return nil
}

// --- answers

func answerCmd(ctx context.Context, c *client.Client, f *client.Fleet, args []string) error {
	if len(args) < 2 {
		return errors.New("usage: bonfire answer <card> <answer...>")
	}
	var ix *pb.Interaction
	for id, x := range f.Interactions {
		if id == args[0] || (strings.HasPrefix(id, args[0]) && x.State == pb.InteractionState_INTERACTION_STATE_PENDING) {
			if ix != nil && ix.Id != args[0] {
				return fmt.Errorf("%q matches several cards", args[0])
			}
			ix = x
		}
	}
	if ix == nil {
		return fmt.Errorf("no card %q", args[0])
	}
	res, err := resolution(ix, args[1:])
	if err != nil {
		return err
	}
	_, err = call(ctx, c, &pb.Envelope{Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{
		InteractionId: ix.Id, Resolution: res, RequestId: uuid(),
	}}})
	var pe *protocol.Error
	if errors.As(err, &pe) && pe.Msg.GetAlreadyResolved() != nil {
		by := pe.Msg.GetAlreadyResolved().GetResolvedBy()
		name := by.GetDeviceName()
		if by.GetDeviceId() == "local" {
			name = "the computer"
		}
		return fmt.Errorf("already answered on %s", name)
	}
	if err == nil {
		fmt.Println("answered")
	}
	return err
}

// resolution builds an answer from command-line words.
func resolution(ix *pb.Interaction, args []string) (*pb.Resolution, error) {
	if args[0] == "handback" {
		return &pb.Resolution{Decision: &pb.Resolution_HandBack{HandBack: &pb.HandBack{}}}, nil
	}
	switch c := ix.Content.(type) {
	case *pb.Interaction_Question:
		qs := c.Question.Questions
		if len(args) != len(qs) {
			return nil, fmt.Errorf("give one answer for each of the %d question(s)", len(qs))
		}
		out := &pb.Answers{}
		for i, q := range qs {
			a := &pb.Answer{Question: q.Question}
			for _, part := range strings.Split(args[i], ",") {
				part = strings.TrimSpace(part)
				idx := slices.IndexFunc(q.Options, func(o *pb.QuestionOption) bool { return strings.EqualFold(o.Label, part) })
				if idx >= 0 {
					a.Selected = append(a.Selected, q.Options[idx].Label)
				}
			}
			if len(a.Selected) == 0 {
				a.Text = args[i]
			}
			out.Answers = append(out.Answers, a)
		}
		return &pb.Resolution{Decision: &pb.Resolution_Answers{Answers: out}}, nil
	case *pb.Interaction_Plan:
		switch args[0] {
		case "approve":
			mode := pb.PlanMode_PLAN_MODE_DEFAULT
			if len(args) > 1 {
				modes := map[string]pb.PlanMode{"auto": pb.PlanMode_PLAN_MODE_AUTO, "accept-edits": pb.PlanMode_PLAN_MODE_ACCEPT_EDITS,
					"default": pb.PlanMode_PLAN_MODE_DEFAULT, "bypass": pb.PlanMode_PLAN_MODE_BYPASS}
				m, ok := modes[args[1]]
				if !ok {
					return nil, fmt.Errorf("unknown mode %q", args[1])
				}
				mode = m
			}
			return &pb.Resolution{Decision: &pb.Resolution_Plan{Plan: &pb.PlanDecision{Approve: true, Mode: mode}}}, nil
		case "reject":
			return &pb.Resolution{Decision: &pb.Resolution_Plan{Plan: &pb.PlanDecision{Feedback: strings.Join(args[1:], " ")}}}, nil
		}
		return nil, errors.New(`a plan takes "approve [mode]" or "reject <feedback>"`)
	case *pb.Interaction_Permission:
		p := c.Permission
		d := &pb.PermissionDecision{Scope: pb.PermissionScope_PERMISSION_SCOPE_ONCE}
		switch args[0] {
		case "allow":
			if !permissionOffersOnce(ix, p) {
				return nil, fmt.Errorf("this card cannot be allowed just once; use %s", formatChoices(permissionChoices(p)))
			}
			d.Allow = true
		case "session":
			d.Allow, d.Scope = true, pb.PermissionScope_PERMISSION_SCOPE_SESSION
		case "always":
			// Cards without an "always" (Claude's) take it as this session.
			d.Allow, d.Scope = true, pb.PermissionScope_PERMISSION_SCOPE_SESSION
			if permissionHasAlways(p) {
				d.Scope = pb.PermissionScope_PERMISSION_SCOPE_ALWAYS
			}
		case "deny":
			d.Message = strings.Join(args[1:], " ")
		default:
			return nil, errors.New(`a permission takes "allow", "session", "always" or "deny [reason]"`)
		}
		// What cannot be undone is allowed once at most (docs/protocol.md §7.1).
		if danger.Of(p) && danger.WiderThanOnce(p, d) {
			return nil, fmt.Errorf("%s: it can only be allowed once (allow) or denied", p.GetDestructiveReason())
		}
		return &pb.Resolution{Decision: &pb.Resolution_Permission{Permission: d}}, nil
	case *pb.Interaction_Dialog:
		dl := c.Dialog
		idx := slices.IndexFunc(dl.Options, func(o *pb.DialogOption) bool { return o.Key == args[0] || strings.EqualFold(o.Label, args[0]) })
		if idx < 0 {
			return nil, fmt.Errorf("no option %q", args[0])
		}
		return &pb.Resolution{Decision: &pb.Resolution_Dialog{Dialog: &pb.DialogChoice{
			OptionKey: dl.Options[idx].Key, Text: strings.Join(args[1:], " "), Rev: dl.Rev,
		}}}, nil
	}
	return nil, errors.New("unknown card")
}

// permissionOffersOnce reports whether a permission card accepts "once":
// runtime cards say so in their options (none without options); screen/hook
// cards say so in their scopes (empty scopes default to once).
func permissionOffersOnce(ix *pb.Interaction, p *pb.PermissionRequest) bool {
	if opts := p.GetOptions(); len(opts) > 0 {
		return slices.ContainsFunc(opts, func(o *pb.PermissionOption) bool { return o.GetKind() == "allow_once" })
	}
	if ix.GetVia() == pb.InteractionVia_INTERACTION_VIA_RUNTIME {
		return false
	}
	scopes := p.GetScopes()
	return len(scopes) == 0 || slices.Contains(scopes, pb.PermissionScope_PERMISSION_SCOPE_ONCE)
}

func permissionHasSession(p *pb.PermissionRequest) bool {
	if opts := p.GetOptions(); len(opts) > 0 {
		return slices.ContainsFunc(opts, func(o *pb.PermissionOption) bool { return o.GetKind() == "allow_session" })
	}
	if slices.Contains(p.GetScopes(), pb.PermissionScope_PERMISSION_SCOPE_SESSION) {
		return true
	}
	return slices.ContainsFunc(p.GetGrants(), func(g *pb.PermissionGrant) bool { return g.GetScope() == pb.PermissionScope_PERMISSION_SCOPE_SESSION })
}

func permissionHasAlways(p *pb.PermissionRequest) bool {
	if opts := p.GetOptions(); len(opts) > 0 {
		return slices.ContainsFunc(opts, func(o *pb.PermissionOption) bool { return o.GetKind() == "allow_always" })
	}
	if slices.Contains(p.GetScopes(), pb.PermissionScope_PERMISSION_SCOPE_ALWAYS) {
		return true
	}
	return slices.ContainsFunc(p.GetGrants(), func(g *pb.PermissionGrant) bool { return g.GetScope() == pb.PermissionScope_PERMISSION_SCOPE_ALWAYS })
}

// permissionChoices lists the CLI answers available when a permission card
// cannot be allowed just once. Destructive cards cannot be allowed wider
// than once, so only "deny" remains.
func permissionChoices(p *pb.PermissionRequest) []string {
	var out []string
	if !danger.Of(p) {
		if permissionHasSession(p) {
			out = append(out, `"session"`)
		}
		if permissionHasAlways(p) {
			out = append(out, `"always"`)
		}
	}
	return append(out, `"deny"`)
}

func formatChoices(choices []string) string {
	switch len(choices) {
	case 0:
		return ""
	case 1:
		return choices[0]
	default:
		return strings.Join(choices[:len(choices)-1], ", ") + " or " + choices[len(choices)-1]
	}
}

func uuid() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
