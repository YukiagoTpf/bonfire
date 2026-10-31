package hub

import (
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/agent/claude"
	"github.com/YukiagoTpf/bonfire/internal/agent/codex"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func fixtureItems(t *testing.T) []*pb.Item {
	t.Helper()
	b, err := claude.OpenTranscript("../agent/claude/testdata/session.jsonl", "", "").Read(1 << 30)
	if err != nil {
		t.Fatal(err)
	}
	for i, it := range b.Items {
		it.Seq = uint64(i + 1)
	}
	return b.Items
}

func TestFoldFixture(t *testing.T) {
	items := fixtureItems(t)
	var f folder
	turns := map[string]*pb.Turn{}
	var order []string
	// Feed in uneven batches, as reports arrive.
	for i := 0; i < len(items); i += 7 {
		end := min(i+7, len(items))
		changed, _ := f.apply(items[i:end])
		for _, tr := range changed {
			if turns[tr.TurnId] == nil {
				order = append(order, tr.TurnId)
			}
			turns[tr.TurnId] = tr
		}
	}
	if len(order) != 8 {
		t.Fatalf("got %d turns, want 8 (6 prompts, a queued prompt, a task notification)", len(order))
	}
	first := turns[order[0]]
	if first.Prompt == "" || first.State != pb.TurnState_TURN_STATE_DONE || first.Stats.Tools != 1 || first.Answer == "" {
		t.Fatalf("first turn %v", first)
	}
	if len(first.Steps) != 2 || first.Steps[0].Kind != pb.StepKind_STEP_KIND_TOOLS || first.Steps[0].Label != "Bash" {
		t.Fatalf("first turn steps %v", first.Steps)
	}
	if third := turns[order[2]]; third.State != pb.TurnState_TURN_STATE_INTERRUPTED {
		t.Fatalf("the rejected command's turn must be interrupted: %v", third.State)
	}
	plan := turns[order[4]]
	if plan.Stats.Tools != 4 || plan.Stats.Thinking != 2 || plan.Stats.DurationMs <= 0 {
		t.Fatalf("plan turn stats %v", plan.Stats)
	}
	// Write, ToolSearch, ExitPlanMode, Bash in one run → one step.
	if plan.Steps[1].Kind != pb.StepKind_STEP_KIND_TOOLS || plan.Steps[1].Count != 4 || plan.Steps[1].Label != "Write, ToolSearch, ExitPlanMode, Bash" {
		t.Fatalf("plan steps %v", plan.Steps)
	}
	// The screenshot turn was superseded by a queued prompt.
	shot := turns[order[5]]
	if shot.State != pb.TurnState_TURN_STATE_DONE || shot.Answer != "" {
		t.Fatalf("screenshot turn %v", shot)
	}
	// A message typed meanwhile and taken in mid-turn belongs to it.
	if len(shot.Interjections) != 1 || shot.Interjections[0] != "and make it smaller" {
		t.Fatalf("screenshot turn interjections %q", shot.Interjections)
	}
	queued := turns[order[6]]
	if queued.Prompt != "also check the logs" || queued.Answer != "It is a cat." || queued.State != pb.TurnState_TURN_STATE_DONE {
		t.Fatalf("queued turn %v", queued)
	}
	wake := turns[order[7]]
	if wake.Prompt != "" || wake.Answer != "The background build passed." {
		t.Fatalf("task notification turn %v", wake)
	}
	for _, id := range order {
		tr := turns[id]
		if tr.SeqFrom > tr.SeqTo {
			t.Fatalf("turn %s range %d..%d", id, tr.SeqFrom, tr.SeqTo)
		}
	}
}

func TestState(t *testing.T) {
	base := func(h pb.HostStatus) *pb.SessionSummary { return &pb.SessionSummary{HostStatus: h} }
	cases := []struct {
		s      *pb.SessionSummary
		online bool
		want   pb.SessionState
	}{
		{base(pb.HostStatus_HOST_STATUS_WORKING), false, pb.SessionState_SESSION_STATE_OFFLINE},
		{base(pb.HostStatus_HOST_STATUS_NOT_RUNNING), true, pb.SessionState_SESSION_STATE_OFFLINE},
		{&pb.SessionSummary{HostStatus: pb.HostStatus_HOST_STATUS_WORKING, PendingInteractions: 1}, true, pb.SessionState_SESSION_STATE_NEEDS_YOU},
		{base(pb.HostStatus_HOST_STATUS_BLOCKED), true, pb.SessionState_SESSION_STATE_NEEDS_YOU},
		{base(pb.HostStatus_HOST_STATUS_WORKING), true, pb.SessionState_SESSION_STATE_WORKING},
		{&pb.SessionSummary{HostStatus: pb.HostStatus_HOST_STATUS_DONE, LastTurnEndedAtMs: 100, SeenAtMs: 50}, true, pb.SessionState_SESSION_STATE_UNREAD},
		{&pb.SessionSummary{HostStatus: pb.HostStatus_HOST_STATUS_DONE, LastTurnEndedAtMs: 100, SeenAtMs: 150}, true, pb.SessionState_SESSION_STATE_IDLE},
		{base(pb.HostStatus_HOST_STATUS_IDLE), true, pb.SessionState_SESSION_STATE_IDLE},
		{base(pb.HostStatus_HOST_STATUS_UNKNOWN), true, pb.SessionState_SESSION_STATE_UNKNOWN},
	}
	for i, c := range cases {
		if got := state(c.s, c.online); got != c.want {
			t.Errorf("case %d: got %v, want %v", i, got, c.want)
		}
	}
}

func TestFoldMarkerStartedTurn(t *testing.T) {
	items := []*pb.Item{
		{Seq: 1, Kind: pb.ItemKind_ITEM_KIND_MARKER, Role: pb.Role_ROLE_SYSTEM, TurnStart: true, TsMs: 1000},
		{Seq: 2, Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "run the tests", TsMs: 1001},
		{Seq: 3, Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, Role: pb.Role_ROLE_ASSISTANT, ToolName: "exec", TsMs: 1500},
		{Seq: 4, Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "also lint", TsMs: 1600}, // steering
		{Seq: 5, Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_ASSISTANT, Text: "All green.", TsMs: 2000},
		{Seq: 6, Kind: pb.ItemKind_ITEM_KIND_MARKER, Role: pb.Role_ROLE_SYSTEM, TurnEnd: true, TsMs: 2100},
	}
	var f folder
	turns, ended := f.apply(items)
	if len(turns) != 1 || !ended {
		t.Fatalf("turns %v ended %v", turns, ended)
	}
	tr := turns[0]
	if tr.Prompt != "run the tests" || tr.Answer != "All green." || tr.State != pb.TurnState_TURN_STATE_DONE || tr.Stats.DurationMs != 1100 {
		t.Fatalf("turn %v", tr)
	}
}

func TestFoldCodexFixture(t *testing.T) {
	b, err := codex.OpenTranscript("../agent/codex/testdata/session.jsonl", "", "").Read(1 << 30)
	if err != nil {
		t.Fatal(err)
	}
	for i, it := range b.Items {
		it.Seq = uint64(i + 1)
	}
	var f folder
	got := map[string]*pb.Turn{}
	var order []string
	changed, _ := f.apply(b.Items)
	for _, tr := range changed {
		if got[tr.TurnId] == nil {
			order = append(order, tr.TurnId)
		}
		got[tr.TurnId] = tr
	}
	if len(order) != 4 {
		t.Fatalf("%d turns", len(order))
	}
	states := []pb.TurnState{pb.TurnState_TURN_STATE_DONE, pb.TurnState_TURN_STATE_DONE, pb.TurnState_TURN_STATE_INTERRUPTED, pb.TurnState_TURN_STATE_DONE}
	for i, id := range order {
		tr := got[id]
		if tr.State != states[i] || tr.Prompt == "" {
			t.Errorf("turn %d: state %v prompt %q", i, tr.State, tr.Prompt)
		}
	}
	last := got[order[3]]
	if last.Answer != "The logo is 256x256, which matches the guidelines." || last.Stats.Tools != 4 || last.Stats.Thinking != 1 {
		t.Fatalf("last turn %v", last)
	}
}

func TestApplyQueue(t *testing.T) {
	items := fixtureItems(t)
	var q []string
	var seen [][]string
	for _, it := range items {
		before := len(q)
		q = applyQueue(q, []*pb.Item{it})
		if len(q) != before {
			seen = append(seen, q)
		}
	}
	want := [][]string{
		{"and make it smaller"},
		{"and make it smaller", "also check the logs"},
		{"also check the logs"},
		nil, // taken as the next prompt
	}
	if len(seen) != len(want) {
		t.Fatalf("queue went %q", seen)
	}
	for i := range want {
		if len(seen[i]) != len(want[i]) || (len(want[i]) > 0 && seen[i][0] != want[i][0]) {
			t.Fatalf("step %d: %q, want %q", i, seen[i], want[i])
		}
	}
	// A take that matches nothing changes nothing.
	if got := applyQueue([]string{"a"}, []*pb.Item{{Kind: pb.ItemKind_ITEM_KIND_MARKER, NoticeKind: "queue_take", Text: "b"}}); len(got) != 1 {
		t.Fatalf("got %q", got)
	}
}
