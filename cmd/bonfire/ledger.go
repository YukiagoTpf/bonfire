package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"google.golang.org/protobuf/encoding/protojson"

	"github.com/YukiagoTpf/bonfire/internal/client"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const ledgerUsage = `project ledger and tasks (from a Bonfire agent session):
  bonfire project log [-n N] [-since <id>] [project]
  bonfire project notes [project]
  bonfire project add "<line>"
  bonfire project note add <kind> "<title>" "<body>"
  bonfire project note edit <id> <rev> <kind> "<title>" "<body>"
  bonfire task state <planning|working|waiting|review|done|failed>
  bonfire task criteria add "<criterion>"
  bonfire task criteria met <number>
  bonfire task criteria tools [tool...]
  bonfire task evidence <file> "<note>"
  bonfire handoff <project> "<text>"
  bonfire fleet [-json]                      Fire Keeper's local status snapshot
Kinds: decision, convention, open, pitfall. Fire Keeper gives a project name or id.
Add -json for the hub's reply as JSON.
`

func ledgerCmd(command string, args []string) error {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help" || args[0] == "help") {
		fmt.Print(ledgerUsage)
		return nil
	}
	if os.Getenv("BONFIRE_SESSION_TOKEN") == "" {
		return errors.New("this command requires a Bonfire agent session token")
	}
	req, asJSON, err := buildLedger(command, args)
	if err != nil {
		return err
	}
	reply, err := teamAsk(&pb.TeamRequest{Op: &pb.TeamRequest_Ledger{Ledger: req}})
	if err != nil {
		return err
	}
	r := reply.GetLedger()
	if r == nil {
		return errors.New("the hub did not return a ledger reply")
	}
	if asJSON {
		b, err := protojson.MarshalOptions{Multiline: true}.Marshal(r)
		if err != nil {
			return err
		}
		fmt.Println(string(b))
		return nil
	}
	printLedger(r)
	return nil
}

func fleetCommand(args []string) error {
	if os.Getenv("BONFIRE_SESSION_TOKEN") != "" {
		err := agentFleetCmd(args)
		var hubErr *teamHubError
		if !errors.As(err, &hubErr) || hubErr.code != protocol.CodeForbidden {
			return err
		}
	}
	return clientCmd("fleet", args)
}

func agentFleetCmd(args []string) error {
	operation := &pb.AgentLedgerRequest{Operation: &pb.AgentLedgerRequest_Fleet{Fleet: true}}
	reply, err := teamAsk(&pb.TeamRequest{Op: &pb.TeamRequest_Ledger{Ledger: operation}})
	if err != nil {
		return err
	}
	update := reply.GetLedgerFleet()
	if update == nil {
		return errors.New("the hub did not return local fleet status")
	}
	asJSON, err := parseAgentFleetArgs(args)
	if err != nil {
		return err
	}

	if asJSON {
		b, err := protojson.MarshalOptions{Multiline: true}.Marshal(update)
		if err != nil {
			return err
		}
		fmt.Println(string(b))
		return nil
	}
	fleet := client.NewFleet()
	fleet.Apply(update)
	printFleet(fleet)
	sort.Slice(update.Projects, func(i, j int) bool { return update.Projects[i].Name < update.Projects[j].Name })
	for _, p := range update.Projects {
		fmt.Printf("project %s  %s\n", p.Id, p.Name)
	}
	return nil
}

func parseAgentFleetArgs(args []string) (bool, error) {
	fs := flag.NewFlagSet("fleet", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print the hub's reply as JSON")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return false, err
	}
	if len(pos) != 0 {
		return false, errors.New("usage: bonfire fleet [-json]")
	}
	return *asJSON, nil
}

func buildLedger(command string, args []string) (*pb.AgentLedgerRequest, bool, error) {
	op := ""
	if command != "handoff" {
		if len(args) == 0 {
			return nil, false, fmt.Errorf("missing %s subcommand", command)
		}
		op, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet(command+" "+op, flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print the hub's reply as JSON")
	var limit *uint
	var since *string
	if command == "project" && op == "log" {
		limit = fs.Uint("n", 20, "number of entries (1-100)")
		since = fs.String("since", "", "only entries after this id")
	}
	pos, err := parseArgs(fs, args)
	if err != nil {
		return nil, false, err
	}
	req := &pb.AgentLedgerRequest{}
	switch command {
	case "project":
		switch op {
		case "log", "notes":
			if len(pos) > 1 {
				return nil, false, errors.New("expected at most one project")
			}
			project := ""
			if len(pos) == 1 {
				project = pos[0]
			}
			if op == "notes" {
				req.Operation = &pb.AgentLedgerRequest_Notes{Notes: &pb.LedgerNotes{ProjectId: project}}
			} else {
				if *limit < 1 || *limit > 100 {
					return nil, false, errors.New("-n must be between 1 and 100")
				}
				req.Operation = &pb.AgentLedgerRequest_Page{Page: &pb.LedgerPage{ProjectId: project, Limit: uint32(*limit), SinceId: *since}}
			}
		case "add":
			if len(pos) < 1 {
				return nil, false, errors.New("missing ledger text")
			}
			req.Operation = &pb.AgentLedgerRequest_Add{Add: &pb.AddLedgerEntry{Text: strings.Join(pos, " ")}}
		case "note":
			n, err := buildNote(pos)
			if err != nil {
				return nil, false, err
			}
			req.Operation = &pb.AgentLedgerRequest_Save{Save: &pb.SaveLedgerNote{Note: n}}
		default:
			return nil, false, fmt.Errorf("unknown project subcommand %q", op)
		}
	case "task":
		t, err := buildTaskEdit(op, pos)
		if err != nil {
			return nil, false, err
		}
		req.Operation = &pb.AgentLedgerRequest_Task{Task: t}
	case "handoff":
		if len(pos) < 2 {
			return nil, false, errors.New("usage: bonfire handoff <project> <text>")
		}
		req.Operation = &pb.AgentLedgerRequest_Draft{Draft: &pb.DraftHandoff{Project: pos[0], Text: strings.Join(pos[1:], " ")}}
	default:
		return nil, false, fmt.Errorf("unknown ledger command %q", command)
	}
	return req, *asJSON, nil
}

func buildNote(pos []string) (*pb.LedgerNote, error) {
	if len(pos) == 0 || (pos[0] != "add" && pos[0] != "edit") {
		return nil, errors.New("expected project note add or edit")
	}
	n := &pb.LedgerNote{}
	op, pos := pos[0], pos[1:]
	if op == "edit" {
		if len(pos) < 2 {
			return nil, errors.New("note edit needs its id and revision")
		}
		rev, err := strconv.ParseUint(pos[1], 10, 64)
		if err != nil || rev == 0 {
			return nil, errors.New("invalid note revision")
		}
		n.Id, n.Rev, pos = pos[0], rev, pos[2:]
	}
	if len(pos) < 3 {
		return nil, errors.New("note needs a kind, title and body")
	}
	kind := pb.LedgerNoteKind_value["LEDGER_NOTE_KIND_"+strings.ToUpper(pos[0])]
	if kind == 0 {
		return nil, fmt.Errorf("unknown note kind %q", pos[0])
	}
	n.Kind, n.Title, n.Body = pb.LedgerNoteKind(kind), pos[1], strings.Join(pos[2:], " ")
	return n, nil
}

func buildTaskEdit(op string, pos []string) (*pb.EditTask, error) {
	t := &pb.EditTask{}
	switch op {
	case "state":
		if len(pos) != 1 {
			return nil, errors.New("task state needs one state")
		}
		state := pb.TaskState_value["TASK_STATE_"+strings.ToUpper(pos[0])]
		if state == 0 {
			return nil, fmt.Errorf("unknown task state %q", pos[0])
		}
		t.Change = &pb.EditTask_State{State: pb.TaskState(state)}
	case "criteria":
		if len(pos) == 0 {
			return nil, errors.New("expected task criteria add, met or tools")
		}
		switch pos[0] {
		case "add":
			if len(pos) < 2 {
				return nil, errors.New("missing criterion text")
			}
			t.Change = &pb.EditTask_Criterion{Criterion: strings.Join(pos[1:], " ")}
		case "met":
			if len(pos) != 2 {
				return nil, errors.New("criterion met needs one number")
			}
			n, err := strconv.ParseUint(pos[1], 10, 32)
			if err != nil || n == 0 {
				return nil, errors.New("criterion number must be a positive integer")
			}
			t.Change = &pb.EditTask_Met{Met: uint32(n)}
		case "tools":
			t.Change = &pb.EditTask_Tools{Tools: &pb.TaskTools{Tools: pos[1:]}}
		default:
			return nil, fmt.Errorf("unknown task criteria subcommand %q", pos[0])
		}
	case "evidence":
		if len(pos) < 2 {
			return nil, errors.New("evidence needs a file and a note")
		}
		blobs, err := shareFiles(pos[:1])
		if err != nil {
			return nil, err
		}
		kind, _, _ := strings.Cut(blobs[0].Mime, "/")
		t.Change = &pb.EditTask_Evidence{Evidence: &pb.TaskEvidence{Blob: blobs[0], Kind: kind, Note: strings.Join(pos[1:], " ")}}
	default:
		return nil, fmt.Errorf("unknown task subcommand %q", op)
	}
	return t, nil
}

func printLedger(r *pb.AgentLedgerReply) {
	switch x := r.Result.(type) {
	case *pb.AgentLedgerReply_Page:
		for _, e := range x.Page.Entries {
			fmt.Printf("%s [%s] %s\n", e.Id, enumName(e.Source, "LEDGER_SOURCE_"), e.Text)
		}
	case *pb.AgentLedgerReply_Notes:
		for _, n := range x.Notes.Notes {
			fmt.Printf("%s rev %d [%s] %s\n%s\n", n.Id, n.Rev, enumName(n.Kind, "LEDGER_NOTE_KIND_"), n.Title, n.Body)
		}
	case *pb.AgentLedgerReply_Entry:
		fmt.Printf("added %s\n", x.Entry.Id)
	case *pb.AgentLedgerReply_Note:
		fmt.Printf("saved %s rev %d\n", x.Note.Id, x.Note.Rev)
	case *pb.AgentLedgerReply_Task:
		fmt.Printf("%s [%s] %s\n", x.Task.Id, enumName(x.Task.State, "TASK_STATE_"), x.Task.Goal)
		for i, c := range x.Task.GetAcceptance().GetCriteria() {
			fmt.Printf("  %d. %s (met: %t)\n", i+1, c.Text, c.Met)
		}
	case *pb.AgentLedgerReply_Handoff:
		fmt.Printf("drafted %s for project %s; waiting for user confirmation\n", x.Handoff.Id, x.Handoff.ProjectId)
	}
}
