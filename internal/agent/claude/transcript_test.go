package claude

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

var update = flag.Bool("update", false, "rewrite golden files")

// render prints items one per line for golden comparison.
func render(items []*pb.Item) string {
	var b strings.Builder
	for _, it := range items {
		kind := strings.TrimPrefix(it.Kind.String(), "ITEM_KIND_")
		role := strings.TrimPrefix(it.Role.String(), "ROLE_")
		fmt.Fprintf(&b, "%-11s %-9s", kind, role)
		for _, f := range []struct {
			on   bool
			name string
		}{{it.TurnStart, "start"}, {it.TurnEnd, "end"}, {it.Queued, "queued"}, {it.IsError, "error"}} {
			if f.on {
				b.WriteString(" +" + f.name)
			}
		}
		if it.NoticeKind != "" {
			b.WriteString(" notice=" + it.NoticeKind)
		}
		if it.ToolName != "" {
			b.WriteString(" tool=" + it.ToolName)
		}
		if it.ToolKind != pb.ToolKind_TOOL_KIND_UNSPECIFIED {
			fmt.Fprintf(&b, " kind=%s", strings.TrimPrefix(it.ToolKind.String(), "TOOL_KIND_"))
		}
		if it.ToolSummary != "" && it.ToolSummary != it.FilePath {
			fmt.Fprintf(&b, " about=%q", it.ToolSummary)
		}
		if it.FilePath != "" {
			b.WriteString(" path=" + it.FilePath)
		}
		if it.LinesAdded+it.LinesRemoved > 0 {
			fmt.Fprintf(&b, " +%d-%d", it.LinesAdded, it.LinesRemoved)
		}
		if it.ToolUseId != "" {
			b.WriteString(" id=…" + it.ToolUseId[max(0, len(it.ToolUseId)-6):])
		}
		if it.Image != nil {
			fmt.Fprintf(&b, " image=%s", it.Image.Mime)
		}
		if it.Text != "" {
			text := strings.ReplaceAll(it.Text, "\n", "⏎")
			if r := []rune(text); len(r) > 60 {
				text = string(r[:60]) + "…"
			}
			fmt.Fprintf(&b, " %q", text)
		}
		b.WriteString("\n")
	}
	return b.String()
}

func TestTranscriptGolden(t *testing.T) {
	tr := OpenTranscript("testdata/session.jsonl", "", "")
	batch, err := tr.Read(1 << 30)
	if err != nil {
		t.Fatal(err)
	}
	if batch.Title != "Spike marker file touch" {
		t.Errorf("title %q", batch.Title)
	}
	got := render(batch.Items)
	golden := "testdata/session.golden"
	if *update {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("items differ from %s (run with -update to accept):\n%s", golden, got)
	}
}

func TestTranscriptIncremental(t *testing.T) {
	data, err := os.ReadFile("testdata/session.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	full, _ := OpenTranscript("testdata/session.jsonl", "", "").Read(1 << 30)

	path := filepath.Join(t.TempDir(), "s.jsonl")
	cut := len(data)/2 + 7 // lands mid-line
	if err := os.WriteFile(path, data[:cut], 0o644); err != nil {
		t.Fatal(err)
	}
	tr := OpenTranscript(path, "", "")
	b1, err := tr.Read(1 << 30)
	if err != nil {
		t.Fatal(err)
	}
	// Reopen from the saved position, as after a daemon restart.
	tr = OpenTranscript(path, tr.History(), b1.Cursor)
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	f.Write(data[cut:])
	f.Close()
	b2, err := tr.Read(1 << 30)
	if err != nil {
		t.Fatal(err)
	}
	if b2.Reset {
		t.Fatal("unexpected reset")
	}
	if got, want := render(append(b1.Items, b2.Items...)), render(full.Items); got != want {
		t.Fatalf("incremental read differs from full read:\n%s\nwant:\n%s", got, want)
	}
}

func TestTranscriptSmallBudget(t *testing.T) {
	full, _ := OpenTranscript("testdata/session.jsonl", "", "").Read(1 << 30)
	tr := OpenTranscript("testdata/session.jsonl", "", "")
	var items []*pb.Item
	for i := 0; i < 1000; i++ {
		b, err := tr.Read(2000)
		if err != nil {
			t.Fatal(err)
		}
		if len(b.Items) == 0 && b.Cursor == fmt.Sprint(fileSize(t, "testdata/session.jsonl")) {
			break
		}
		items = append(items, b.Items...)
	}
	if render(items) != render(full.Items) {
		t.Fatal("budgeted reads differ from a full read")
	}
}

func TestTranscriptReplacedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	os.WriteFile(path, []byte(`{"type":"user","message":{"role":"user","content":"first"},"turnOrigin":"human"}`+"\n"), 0o644)
	tr := OpenTranscript(path, "", "")
	if _, err := tr.Read(1 << 20); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(path, []byte(`{"type":"user","message":{"role":"user","content":"other"},"turnOrigin":"human"}`+"\n"), 0o644)
	b, err := tr.Read(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	if !b.Reset || len(b.Items) != 1 || b.Items[0].Text != "other" {
		t.Fatalf("got reset=%v items=%v", b.Reset, b.Items)
	}
}

func TestReadItemAt(t *testing.T) {
	full, _ := OpenTranscript("testdata/session.jsonl", "", "").Read(1 << 30)
	for _, it := range full.Items {
		if it.Kind != pb.ItemKind_ITEM_KIND_TOOL_USE {
			continue
		}
		got, err := ReadItemAt("testdata/session.jsonl", it.Source)
		if err != nil {
			t.Fatal(err)
		}
		if got.ToolUseId != it.ToolUseId || got.ToolInput != it.ToolInput {
			t.Fatalf("ReadItemAt(%s) = %v, want %v", it.Source, got, it)
		}
	}
}

func fileSize(t *testing.T, path string) int64 {
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return st.Size()
}

func TestAPIErrorAnswer(t *testing.T) {
	// Claude gave up: its last words are the error, not an answer.
	line := `{"type":"assistant","isApiErrorMessage":true,"timestamp":"2026-11-02T12:00:00Z","message":{"role":"assistant","content":[{"type":"text","text":"API Error: 529 {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\"}}"}]}}`
	items, _ := parseLine([]byte(line), 0, nil)
	if len(items) != 1 || items[0].NoticeKind != "api_error" || items[0].Kind != pb.ItemKind_ITEM_KIND_NOTICE {
		t.Fatalf("items %v", items)
	}
	if e := items[0].ApiError; e.Kind != "overloaded" || e.Status != 529 || !e.Temporary || !e.GaveUp {
		t.Fatalf("error %v", e)
	}
}

// TestInterruptedBeforeAnswer: Esc right after a prompt, before Claude
// answers, leaves only the prompt in the transcript (recorded with Claude
// Code 2.1.308): no "[Request interrupted by user]", nothing ends the turn.
// The hub ends it once herdr says Claude stopped (hub/stalled.go, F27).
func TestInterruptedBeforeAnswer(t *testing.T) {
	b, err := OpenTranscript("testdata/interrupted-early.jsonl", "", "").Read(1 << 30)
	if err != nil {
		t.Fatal(err)
	}
	last := b.Items[len(b.Items)-1]
	if !last.TurnStart || last.Role != pb.Role_ROLE_USER || !strings.HasPrefix(last.Text, "Write a 600-word essay") {
		t.Fatalf("last item %v", last)
	}
	for _, it := range b.Items {
		if it.TurnEnd && it.NoticeKind == "interrupted" {
			t.Fatalf("an interruption the transcript does not hold: %v", it)
		}
	}
}

func TestTaskNotice(t *testing.T) {
	expiry := `<task-notification>
<task-id>bbattvhln</task-id>
<summary>Monitor event: "workers idle or reports written"</summary>
<event>[Monitor expired after 30m with 5 events delivered. Re-arm it if you still need the watch.]</event>
</task-notification>`
	it := taskNotice(expiry)
	if it.NoticeKind != "task_notification" || it.TaskId != "bbattvhln" || it.ToolUseId != "" || !it.TaskEnded || it.IsError {
		t.Fatalf("expiry %+v", it)
	}

	event := `<task-notification>
<task-id>bih30b9bs</task-id>
<summary>Monitor event: "workers idle or reports written"</summary>
<event>STATUS pane-a working -&gt; done</event>
</task-notification>`
	it = taskNotice(event)
	if it.TaskId != "bih30b9bs" || it.TaskEnded || it.ToolUseId != "" {
		t.Fatalf("event %+v", it)
	}

	failed := `<task-notification>
<task-id>b8a6r0cvu</task-id>
<tool-use-id>toolu_01YMNNeqyPs5TcdgQFu4RLSQ</tool-use-id>
<status>failed</status>
<summary>Background command "make test" failed with exit code 1</summary>
</task-notification>`
	it = taskNotice(failed)
	if it.TaskId != "b8a6r0cvu" || it.ToolUseId != "toolu_01YMNNeqyPs5TcdgQFu4RLSQ" || !it.TaskEnded || !it.IsError {
		t.Fatalf("failed %+v", it)
	}

	killed := `<task-notification>
<task-id>a54fe47074bab4352</task-id>
<tool-use-id>toolu_014QupTgbJ9ssqEk99o2HLUo</tool-use-id>
<status>killed</status>
<summary>Agent "review" was stopped by Claude</summary>
</task-notification>`
	it = taskNotice(killed)
	if it.TaskId != "a54fe47074bab4352" || !it.TaskEnded || it.IsError {
		t.Fatalf("killed %+v", it)
	}
}

func TestTaskNoticeFromTranscript(t *testing.T) {
	b, err := OpenTranscript("testdata/task-notice.jsonl", "", "").Read(1 << 30)
	if err != nil {
		t.Fatal(err)
	}
	var notices []*pb.Item
	for _, it := range b.Items {
		if it.NoticeKind == "task_notification" {
			notices = append(notices, it)
		}
	}
	if len(notices) != 3 {
		t.Fatalf("notices %d: %s", len(notices), render(b.Items))
	}
	if notices[0].TaskId != "bih30b9bs" || notices[0].TaskEnded || notices[0].Kind != pb.ItemKind_ITEM_KIND_NOTICE {
		t.Fatalf("event %+v", notices[0])
	}
	if notices[1].TaskId != "bbattvhln" || !notices[1].TaskEnded || notices[1].Kind != pb.ItemKind_ITEM_KIND_MARKER {
		t.Fatalf("expiry %+v", notices[1])
	}
	if notices[2].TaskId != "b8a6r0cvu" || !notices[2].TaskEnded || !notices[2].IsError {
		t.Fatalf("failed %+v", notices[2])
	}
}
