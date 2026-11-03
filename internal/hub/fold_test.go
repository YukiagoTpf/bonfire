package hub

import (
	"strings"
	"testing"
	"unicode/utf8"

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
		{Seq: 4, Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "also lint", Queued: true, TsMs: 1600, // steering
			Attachments: []*pb.Attachment{{BlobId: "0123456789abcdef0123456789abcdef", Mime: "image/png"}}},
		{Seq: 5, Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, Role: pb.Role_ROLE_ASSISTANT, ToolName: "exec", TsMs: 1700},
		{Seq: 6, Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_ASSISTANT, Text: "All green.", TsMs: 2000},
		{Seq: 7, Kind: pb.ItemKind_ITEM_KIND_MARKER, Role: pb.Role_ROLE_SYSTEM, TurnEnd: true, TsMs: 2100},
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
	if len(tr.Interjections) != 1 || tr.Interjections[0] != "also lint" {
		t.Fatalf("steering shows as taken in mid-turn: %v", tr.Interjections)
	}
	// Where it was taken in: the calls before and after it are two steps.
	if len(tr.InterjectionSeqs) != 1 || tr.InterjectionSeqs[0] != 4 {
		t.Fatalf("interjection seqs %v", tr.InterjectionSeqs)
	}
	// Its image goes with it, not into the steps.
	if a := tr.InterjectionAttachments; len(a) != 1 || a[0].Seq != 4 || a[0].Mime != "image/png" || len(tr.Images) != 0 {
		t.Fatalf("interjection attachments %v, images %v", a, tr.Images)
	}
	if len(tr.Steps) != 3 || tr.Steps[0].SeqTo != 3 || tr.Steps[1].SeqFrom != 5 {
		t.Fatalf("steps around the interjection %v", tr.Steps)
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

func TestFoldStepsEditsActivity(t *testing.T) {
	ts := int64(1_000_000)
	n := uint64(0)
	item := func(it *pb.Item) *pb.Item {
		n++
		ts += 1000
		it.Seq, it.TsMs = n, ts
		return it
	}
	use := func(id string, kind pb.ToolKind, summary, path string, added, removed uint32) *pb.Item {
		return item(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, Role: pb.Role_ROLE_ASSISTANT, ToolUseId: id, ToolName: "T",
			ToolKind: kind, ToolSummary: summary, FilePath: path, LinesAdded: added, LinesRemoved: removed})
	}
	result := func(id string, failed bool) *pb.Item {
		return item(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_RESULT, Role: pb.Role_ROLE_USER, ToolUseId: id, IsError: failed})
	}
	text := func(s string) *pb.Item {
		return item(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_ASSISTANT, Text: s})
	}
	var f folder
	fold := func(items ...*pb.Item) *pb.Turn {
		t.Helper()
		changed, _ := f.apply(items)
		return changed[len(changed)-1]
	}

	tr := fold(item(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "fix it", TurnStart: true}),
		text("Looking."),
		use("a", pb.ToolKind_TOOL_KIND_RUN, "go test ./...", "", 0, 0))
	if tr.ActivityKind != pb.ToolKind_TOOL_KIND_RUN || tr.Activity != "go test ./..." || tr.ActivitySinceMs != ts {
		t.Fatalf("running a command: %v %q %d", tr.ActivityKind, tr.Activity, tr.ActivitySinceMs)
	}
	tr = fold(result("a", false))
	if tr.ActivityKind != pb.ToolKind_TOOL_KIND_UNSPECIFIED || tr.Activity != "" || tr.ActivitySinceMs != ts {
		t.Fatalf("thinking after the command: %v %q", tr.ActivityKind, tr.Activity)
	}
	// Two edits to one file and one to another; a rejected one does not count.
	tr = fold(use("b", pb.ToolKind_TOOL_KIND_EDIT, "a.go", "a.go", 3, 1),
		use("c", pb.ToolKind_TOOL_KIND_EDIT, "b.go", "b.go", 1, 0),
		result("b", false), result("c", false),
		use("d", pb.ToolKind_TOOL_KIND_EDIT, "a.go", "a.go", 2, 2),
		use("e", pb.ToolKind_TOOL_KIND_EDIT, "c.go", "c.go", 9, 0))
	if tr.Activity != "c.go" {
		t.Fatalf("the latest call still running: %q", tr.Activity)
	}
	tr = fold(result("d", false), result("e", true), use("f", pb.ToolKind_TOOL_KIND_READ, "x", "x", 0, 0), result("f", false),
		text(strings.Repeat("长", 2000)),
		item(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_MARKER, Role: pb.Role_ROLE_SYSTEM, TurnEnd: true}))
	if len(tr.Edits) != 2 || tr.Edits[0].Path != "a.go" || tr.Edits[0].LinesAdded != 5 || tr.Edits[0].LinesRemoved != 3 ||
		tr.Edits[1].Path != "b.go" || tr.Edits[1].LinesAdded != 1 {
		t.Fatalf("edits %v", tr.Edits)
	}
	if tr.State != pb.TurnState_TURN_STATE_DONE || tr.Activity != "" {
		t.Fatalf("done turn %v %q", tr.State, tr.Activity)
	}
	// Text, tools, text: each text in order, the calls tallied by kind.
	if len(tr.Steps) != 3 {
		t.Fatalf("steps %v", tr.Steps)
	}
	s0, s1, s2 := tr.Steps[0], tr.Steps[1], tr.Steps[2]
	if s0.Kind != pb.StepKind_STEP_KIND_TEXT || s0.Text != "Looking." || s0.TextFullSize != 0 {
		t.Fatalf("first text %v", s0)
	}
	if s1.Kind != pb.StepKind_STEP_KIND_TOOLS || s1.StartedAtMs != s0.EndedAtMs || s1.EndedAtMs <= s1.StartedAtMs {
		t.Fatalf("tools step times %v", s1)
	}
	tallies := map[pb.ToolKind]uint32{}
	for _, c := range s1.Tools {
		tallies[c.Kind] = c.Count
	}
	if len(tallies) != 3 || tallies[pb.ToolKind_TOOL_KIND_RUN] != 1 || tallies[pb.ToolKind_TOOL_KIND_EDIT] != 4 || tallies[pb.ToolKind_TOOL_KIND_READ] != 1 {
		t.Fatalf("tallies %v", s1.Tools)
	}
	if s2.TextFullSize != 6000 || len(s2.Text) > maxStepText || !utf8.ValidString(s2.Text) {
		t.Fatalf("long text cut to %d bytes, full %d", len(s2.Text), s2.TextFullSize)
	}
	if tr.Answer != strings.Repeat("长", 2000) {
		t.Fatal("the answer keeps the whole last text")
	}
}

// /effort and /model run without the model: their output ends their turn.
func TestFoldLocalCommand(t *testing.T) {
	var f folder
	items := []*pb.Item{
		{Seq: 1, Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "/effort", TurnStart: true, TsMs: 1000},
		{Seq: 2, Kind: pb.ItemKind_ITEM_KIND_NOTICE, Role: pb.Role_ROLE_SYSTEM, NoticeKind: "local_command", Text: "Set effort level to high (this session only)", TsMs: 1500},
		{Seq: 3, Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "/review", TurnStart: true, TsMs: 2000},
		{Seq: 4, Kind: pb.ItemKind_ITEM_KIND_THINKING, Role: pb.Role_ROLE_ASSISTANT, TsMs: 2100},
		{Seq: 5, Kind: pb.ItemKind_ITEM_KIND_NOTICE, Role: pb.Role_ROLE_SYSTEM, NoticeKind: "local_command", Text: "x", TsMs: 2200},
	}
	turns, ended := f.apply(items[:2])
	if !ended || turns[0].State != pb.TurnState_TURN_STATE_DONE || turns[0].Steps[0].Text != "Set effort level to high (this session only)" {
		t.Fatalf("local command turn %v", turns)
	}
	// A command that went to the model ends as usual.
	turns, _ = f.apply(items[2:])
	if last := turns[len(turns)-1]; last.State != pb.TurnState_TURN_STATE_RUNNING {
		t.Fatalf("model turn %v", last)
	}
	// A picker closed without a choice ends its turn too.
	turns, ended = f.apply([]*pb.Item{
		{Seq: 6, Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "/model", TurnStart: true, TsMs: 3000},
		{Seq: 7, Kind: pb.ItemKind_ITEM_KIND_NOTICE, Role: pb.Role_ROLE_SYSTEM, NoticeKind: "unchanged", Text: "Kept model as Opus 5.5", TsMs: 3100},
	})
	if last := turns[len(turns)-1]; !ended || last.State != pb.TurnState_TURN_STATE_DONE || last.Steps[0].Label != "unchanged" {
		t.Fatalf("unchanged turn %v", last)
	}
}

func TestFoldAttachments(t *testing.T) {
	seq := uint64(0)
	item := func(it *pb.Item) *pb.Item {
		seq++
		it.Seq = seq
		return it
	}
	img := func(id, toolUse string) *pb.Item {
		return item(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_IMAGE, Role: pb.Role_ROLE_USER, ToolUseId: toolUse,
			Image: &pb.Image{BlobId: id, Mime: "image/png", Width: 4, Height: 3}})
	}
	pdf := &pb.Attachment{BlobId: "f1", Name: "a.pdf", Mime: "application/pdf"}
	var f folder
	changed, _ := f.apply([]*pb.Item{
		item(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "看看", TurnStart: true, Attachments: []*pb.Attachment{pdf}}),
		img("i1", ""),
		item(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, Role: pb.Role_ROLE_ASSISTANT, ToolUseId: "t1", ToolName: "screenshot"}),
		item(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_RESULT, Role: pb.Role_ROLE_USER, ToolUseId: "t1"}),
		img("i2", "t1"),
		img("", "t1"), // an image the machine does not keep
		item(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, Role: pb.Role_ROLE_ASSISTANT, ToolUseId: "t2", ToolName: "Bash"}),
		item(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_RESULT, Role: pb.Role_ROLE_USER, ToolUseId: "t2",
			Attachments: []*pb.Attachment{{BlobId: "v1", Name: "demo.mp4", Mime: "video/mp4"}}}),
	})
	tr := changed[len(changed)-1]
	if tr.Prompt != "看看" || len(tr.PromptAttachments) != 2 || tr.PromptAttachments[0].Name != "a.pdf" ||
		tr.PromptAttachments[1].BlobId != "i1" || tr.PromptAttachments[1].Width != 4 {
		t.Fatalf("prompt attachments: %v", tr.PromptAttachments)
	}
	if len(tr.Images) != 1 || tr.Images[0].BlobId != "i2" {
		t.Fatalf("images of the turn: %v", tr.Images)
	}
	if len(tr.Shared) != 1 || tr.Shared[0].Name != "demo.mp4" || tr.Shared[0].Seq != 8 {
		t.Fatalf("sent with bonfire share, where: %v", tr.Shared)
	}
	if len(tr.Steps) != 1 || tr.Steps[0].Kind != pb.StepKind_STEP_KIND_TOOLS {
		t.Fatalf("the user's image is no step; the screenshot stays in its tools step: %v", tr.Steps)
	}
}
