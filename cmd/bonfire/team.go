package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"google.golang.org/protobuf/encoding/protojson"

	"github.com/YukiagoTpf/bonfire/internal/daemon"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const teamUsage = `agent teams (run by a keeper or leader agent, docs/architecture.md §5.8):
  bonfire team spawn [-role leader|worker] [-agent launcher] [-machine m] [-dir d] [-title t] "<task>"
  bonfire team send <session> "<text>"
  bonfire team status [session...]
  bonfire team result <session> [result-id]
  bonfire team wait [session...] [-until done|needs|any] [-timeout seconds]
  bonfire team answer <card> <answer...>          answers as for bonfire answer
  bonfire team brief [-goal g] [-now n] [-ask a] [-outcome o]
  bonfire team escalate "<question>" | -card <card>  [-file f]...  files go along to the user
  bonfire team done ["<outcome>"]
  bonfire team stop <session>
For spawn, send and escalate, reuse -request-id <id> on retries.
Add -json for the hub's reply as JSON. <session> is an id, an id prefix or a title.
`

// teamCmd is `bonfire team …`: an agent manages its team through the
// daemon, which asks the hub as that agent's session (docs/protocol.md
// §12.4).
func teamCmd(args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(os.Stderr, teamUsage)
		if len(args) == 0 {
			return errors.New("missing subcommand")
		}
		return nil
	}
	op, args := args[0], args[1:]
	fs := flag.NewFlagSet("team "+op, flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print the hub's reply as JSON")
	var requestID string
	if op == "spawn" || op == "send" || op == "escalate" {
		fs.StringVar(&requestID, "request-id", uuid(), "reuse this id when retrying")
	}
	build, ok := teamOps[op]
	if !ok {
		fmt.Fprint(os.Stderr, teamUsage)
		return fmt.Errorf("unknown team command %q", op)
	}
	req, err := build(fs, args)
	if err != nil {
		return err
	}
	if req == nil {
		return nil // answered already (answer runs two requests)
	}
	req.RequestId = requestID
	reply, err := teamAsk(req)
	if err != nil {
		return err
	}
	printTeamReply(reply, *asJSON)
	return nil
}

type teamBuilder func(fs *flag.FlagSet, args []string) (*pb.TeamRequest, error)

var teamOps = map[string]teamBuilder{
	"spawn":  teamSpawn,
	"send":   teamSend,
	"status": teamStatus,
	"result": func(fs *flag.FlagSet, args []string) (*pb.TeamRequest, error) {
		pos, err := parseArgs(fs, args)
		if err != nil {
			return nil, err
		}
		if len(pos) < 1 || len(pos) > 2 {
			return nil, errors.New("usage: bonfire team result <session> [result-id]")
		}
		return &pb.TeamRequest{Op: &pb.TeamRequest_Result{Result: strings.Join(pos, " ")}}, nil
	},
	"wait":     teamWait,
	"answer":   teamAnswer,
	"brief":    teamBrief,
	"escalate": teamEscalate,
	"done":     teamDone,
	"stop":     teamStop,
}

func teamSpawn(fs *flag.FlagSet, args []string) (*pb.TeamRequest, error) {
	role := fs.String("role", "", "leader or worker (default: one below you)")
	launcher := fs.String("agent", "", "launcher on the target machine (default: your agent's)")
	machine := fs.String("machine", "", "machine name (default: this one)")
	dir := fs.String("dir", "", "working directory (default: yours)")
	task := fs.String("task", "", "existing project task ID (Keeper only)")
	title := fs.String("title", "", "short task name, 12 characters or less")
	model := fs.String("model", "", "model")
	effort := fs.String("effort", "", "effort")
	mode := fs.String("mode", "", "permission mode")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return nil, err
	}
	if len(pos) == 0 {
		return nil, errors.New(`usage: bonfire team spawn [-role leader|worker] [-title t] [-dir d] "<task>"`)
	}
	s := &pb.TeamSpawn{TaskId: *task, Launcher: *launcher, Machine: *machine, Prompt: strings.Join(pos, " "),
		Title: *title, Model: *model, Effort: *effort, PermissionMode: *mode}
	switch *role {
	case "":
	case "leader":
		s.Role = pb.SessionRole_SESSION_ROLE_LEADER
	case "worker":
		s.Role = pb.SessionRole_SESSION_ROLE_WORKER
	default:
		return nil, fmt.Errorf("-role is leader or worker, not %q", *role)
	}
	if *dir != "" {
		// Relative to the caller, on this machine; another machine's as is.
		s.Cwd = *dir
		if *machine == "" && !filepath.IsAbs(*dir) {
			if s.Cwd, err = filepath.Abs(*dir); err != nil {
				return nil, err
			}
		}
	}
	return &pb.TeamRequest{Op: &pb.TeamRequest_Spawn{Spawn: s}}, nil
}

func teamSend(fs *flag.FlagSet, args []string) (*pb.TeamRequest, error) {
	pos, err := parseArgs(fs, args)
	if err != nil {
		return nil, err
	}
	if len(pos) < 2 {
		return nil, errors.New(`usage: bonfire team send <session> "<text>"`)
	}
	return &pb.TeamRequest{Op: &pb.TeamRequest_Send{Send: &pb.TeamSend{Session: pos[0], Text: strings.Join(pos[1:], " ")}}}, nil
}

func teamStatus(fs *flag.FlagSet, args []string) (*pb.TeamRequest, error) {
	pos, err := parseArgs(fs, args)
	if err != nil {
		return nil, err
	}
	return &pb.TeamRequest{Op: &pb.TeamRequest_Status{Status: &pb.TeamStatus{Sessions: pos}}}, nil
}

func teamWait(fs *flag.FlagSet, args []string) (*pb.TeamRequest, error) {
	until := fs.String("until", "any", "done, needs or any")
	timeout := fs.Uint("timeout", 600, "seconds, at most 600")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return nil, err
	}
	w := &pb.TeamWait{Sessions: pos, TimeoutS: uint32(min(*timeout, 600))}
	switch *until {
	case "done":
		w.Until = pb.TeamWaitUntil_TEAM_WAIT_UNTIL_DONE
	case "needs":
		w.Until = pb.TeamWaitUntil_TEAM_WAIT_UNTIL_NEEDS
	case "any":
		w.Until = pb.TeamWaitUntil_TEAM_WAIT_UNTIL_ANY
	default:
		return nil, fmt.Errorf("-until is done, needs or any, not %q", *until)
	}
	return &pb.TeamRequest{Op: &pb.TeamRequest_Wait{Wait: w}}, nil
}

// teamAnswer looks the card up among the team's open cards (the answer's
// words depend on its kind), then answers it.
func teamAnswer(fs *flag.FlagSet, args []string) (*pb.TeamRequest, error) {
	pos, err := parseTeamAnswerArgs(fs, args)
	if err != nil {
		return nil, err
	}
	st, err := teamAsk(&pb.TeamRequest{Op: &pb.TeamRequest_Status{Status: &pb.TeamStatus{}}})
	if err != nil {
		return nil, err
	}
	ix, err := findCard(st.GetMembers(), pos[0])
	if err != nil {
		return nil, err
	}
	res, err := resolution(ix, pos[1:])
	if err != nil {
		return nil, err
	}
	return &pb.TeamRequest{Op: &pb.TeamRequest_Answer{Answer: &pb.TeamAnswer{InteractionId: ix.Id, Resolution: res}}}, nil
}

func parseTeamAnswerArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	pos, err := parseArgs(fs, args)
	if err != nil {
		return nil, err
	}
	if len(pos) < 2 {
		return nil, errors.New("usage: bonfire team answer <card> <answer...>")
	}
	return pos, nil
}

// findCard finds an open card by id or id prefix.
func findCard(members []*pb.TeamMember, q string) (*pb.Interaction, error) {
	var found *pb.Interaction
	for _, m := range members {
		for _, ix := range m.GetOpen() {
			if ix.Id == q {
				return ix, nil
			}
			if strings.HasPrefix(ix.Id, q) {
				if found != nil {
					return nil, fmt.Errorf("%q matches several cards", q)
				}
				found = ix
			}
		}
	}
	if found == nil {
		return nil, fmt.Errorf("no open card %q in your team (bonfire team status lists them)", q)
	}
	return found, nil
}

func teamBrief(fs *flag.FlagSet, args []string) (*pb.TeamRequest, error) {
	goal := fs.String("goal", "", "what it is for, one line")
	now := fs.String("now", "", "where it stands, one line")
	ask := fs.String("ask", "", "what you need from the user; empty: nothing")
	outcome := fs.String("outcome", "", "what came of it")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return nil, err
	}
	if len(pos) > 0 {
		return nil, errors.New("usage: bonfire team brief [-goal g] [-now n] [-ask a] [-outcome o]")
	}
	return &pb.TeamRequest{Op: &pb.TeamRequest_Brief{Brief: &pb.Brief{Goal: *goal, Now: *now, Ask: *ask, Outcome: *outcome}}}, nil
}

func teamEscalate(fs *flag.FlagSet, args []string) (*pb.TeamRequest, error) {
	card := fs.String("card", "", "pass this card of your team up instead")
	var files fileList
	fs.Var(&files, "file", "send this file along, as bonfire share does (repeatable)")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return nil, err
	}
	if (*card == "") == (len(pos) == 0) {
		return nil, errors.New(`usage: bonfire team escalate "<question>" | -card <card> [-file f]...`)
	}
	atts, err := shareFiles(files)
	if err != nil {
		return nil, err
	}
	return &pb.TeamRequest{Op: &pb.TeamRequest_Escalate{Escalate: &pb.TeamEscalate{Text: strings.Join(pos, " "), InteractionId: *card, Attachments: atts}}}, nil
}

// shareFiles puts files where the hub can fetch them, like bonfire share,
// and prints the same line for each, so they also show in the agent's
// own conversation.
func shareFiles(paths []string) ([]*pb.Attachment, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	home, err := daemon.Home()
	if err != nil {
		return nil, err
	}
	var out []*pb.Attachment
	for _, p := range paths {
		abs, err := filepath.Abs(p)
		if err != nil {
			return nil, err
		}
		a, err := daemon.ShareFile(home, abs)
		if err != nil {
			return nil, err
		}
		fmt.Println(daemon.ShareLine(a))
		out = append(out, a)
	}
	return out, nil
}

func teamDone(fs *flag.FlagSet, args []string) (*pb.TeamRequest, error) {
	pos, err := parseArgs(fs, args)
	if err != nil {
		return nil, err
	}
	return &pb.TeamRequest{Op: &pb.TeamRequest_Done{Done: &pb.TeamDone{Outcome: strings.Join(pos, " ")}}}, nil
}

func teamStop(fs *flag.FlagSet, args []string) (*pb.TeamRequest, error) {
	pos, err := parseArgs(fs, args)
	if err != nil {
		return nil, err
	}
	if len(pos) != 1 {
		return nil, errors.New("usage: bonfire team stop <session>")
	}
	return &pb.TeamRequest{Op: &pb.TeamRequest_Stop{Stop: &pb.TeamStop{Session: pos[0]}}}, nil
}

// teamTarget resolves the daemon socket and builds the local request from
// process identity environment variables (runtime BONFIRE_* or legacy herdr).
func teamTarget(op []byte) (string, daemon.TeamLocalRequest, error) {
	sock := os.Getenv("BONFIRE_SOCKET")
	if sock == "" {
		home, err := daemon.Home()
		if err != nil {
			return "", daemon.TeamLocalRequest{}, err
		}
		sock = daemon.SocketPath(home)
	}
	return sock, daemon.TeamLocalRequest{
		Launch:       os.Getenv("BONFIRE_LAUNCH"),
		Pane:         os.Getenv("HERDR_PANE_ID"),
		EnvID:        os.Getenv("BONFIRE_ENV_ID"),
		SessionID:    os.Getenv("BONFIRE_SESSION_ID"),
		SessionToken: os.Getenv("BONFIRE_SESSION_TOKEN"),
		Op:           op,
	}, nil
}

type teamHubError struct {
	code, message string
}

func (e *teamHubError) Error() string { return e.message }

// teamAsk sends one request through the daemon.
func teamAsk(req *pb.TeamRequest) (*pb.TeamReply, error) {
	op, err := protojson.Marshal(req)
	if err != nil {
		return nil, err
	}
	sock, localReq, err := teamTarget(op)
	if err != nil {
		return nil, err
	}
	resp, err := daemon.Team(sock, localReq, daemon.TeamWaitFor(req))
	if err != nil {
		return nil, err
	}
	if resp.Error != "" {
		if resp.ErrorCode != "" {
			return nil, &teamHubError{code: resp.ErrorCode, message: resp.Error}
		}
		return nil, errors.New(resp.Error)
	}
	var reply pb.TeamReply
	if err := protojson.Unmarshal(resp.Reply, &reply); err != nil {
		return nil, err
	}
	return &reply, nil
}

func printTeamReply(r *pb.TeamReply, asJSON bool) {
	if asJSON {
		b, _ := protojson.MarshalOptions{Multiline: true, Indent: "  "}.Marshal(r)
		fmt.Println(string(b))
		return
	}
	if r.GetMessage() != "" {
		fmt.Println(r.GetMessage())
	} else if r.GetTimedOut() {
		fmt.Println("timed out")
	}
	for _, m := range r.GetMembers() {
		fmt.Println(memberLine(m))
		b := m.GetBrief()
		for _, l := range [][2]string{{"goal", b.GetGoal()}, {"now", b.GetNow()}, {"ask", b.GetAsk()}, {"outcome", b.GetOutcome()}} {
			if l[1] != "" {
				fmt.Printf("  %s: %s\n", l[0], short(l[1], 200))
			}
		}
		if t := m.GetLastText(); t != "" {
			fmt.Printf("  last: %s\n", short(t, 300))
		}
		if c := m.GetTeam(); c.GetWorkers() > 0 {
			fmt.Printf("  workers: %d (%d working, %d waiting, %d idle, %d failed)\n", c.GetWorkers(), c.GetWorking(), c.GetWaiting(), c.GetIdle(), c.GetFailed())
		}
		for _, ix := range m.GetOpen() {
			printCard(ix)
		}
	}
}

func memberLine(m *pb.TeamMember) string {
	parts := []string{m.GetTitle(), "[" + enumName(m.GetRole(), "SESSION_ROLE_") + "]", enumName(m.GetState(), "SESSION_STATE_"), m.GetRef().GetSessionId()}
	if m.GetPaneId() != "" {
		parts = append(parts, "pane "+m.GetPaneId())
	}
	return strings.Join(parts, "  ")
}
