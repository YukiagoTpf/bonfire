package claude

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/agent"
)

// queueTranscript writes queue operations the way Claude Code 2.1.308 does
// (recorded in a test pane, 2026-11-02).
func queueTranscript(t *testing.T, ops ...[2]string) string {
	t.Helper()
	var b strings.Builder
	// A long line (an image result) first: it is skipped, not choked on.
	b.WriteString(`{"type":"user","message":{"role":"user","content":"` + strings.Repeat("x", 300<<10) + `"}}` + "\n")
	for _, op := range ops {
		line := `{"type":"queue-operation","operation":"` + op[0] + `","timestamp":"2026-11-02T11:20:00.000Z"`
		if op[1] != "" {
			line += `,"content":` + quote(op[1])
		}
		b.WriteString(line + "}\n")
	}
	p := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(p, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func quote(s string) string {
	return `"` + strings.NewReplacer(`"`, `\"`, "\n", `\n`).Replace(s) + `"`
}

func TestQueued(t *testing.T) {
	a := &Adapter{}
	p := queueTranscript(t,
		[2]string{"enqueue", "<task-notification>\n<task-id>b1</task-id>"},
		[2]string{"enqueue", "first: reply A"},
		[2]string{"enqueue", "second: reply B"},
		// Send now: everything taken mid-turn.
		[2]string{"remove", "<task-notification>\n<task-id>b1</task-id>"},
		[2]string{"remove", "first: reply A"},
		[2]string{"remove", "second: reply B"},
		// A scheduled wakeup: in and straight out, by position.
		[2]string{"enqueue", "check the build"},
		[2]string{"dequeue", ""},
		[2]string{"enqueue", "one"},
		[2]string{"enqueue", "two\nlines"},
		[2]string{"enqueue", "three"},
	)
	got, err := a.Queued(agent.QueueSource{Transcript: p})
	if err != nil || !slices.Equal(got, []string{"one", "two\nlines", "three"}) {
		t.Fatalf("queued %q %v", got, err)
	}

	// Up takes them all back into the prompt box.
	p = queueTranscript(t,
		[2]string{"enqueue", "one"},
		[2]string{"enqueue", "two"},
		[2]string{"popAll", "one"},
		[2]string{"popAll", "two"},
		[2]string{"enqueue", "two"},
	)
	if got, _ := a.Queued(agent.QueueSource{Transcript: p}); !slices.Equal(got, []string{"two"}) {
		t.Fatalf("after Up and queueing one again: %q", got)
	}
	batch, err := OpenTranscript(p, "", "").Read(1 << 30)
	if err != nil {
		t.Fatal(err)
	}
	var marks []string
	for _, it := range batch.Items {
		if it.NoticeKind != "" {
			marks = append(marks, it.NoticeKind+" "+it.Text)
		}
	}
	want := []string{"queue_add one", "queue_add two", "queue_take one", "queue_take two", "queue_add two"}
	if !slices.Equal(marks, want) {
		t.Fatalf("markers %q", marks)
	}
}

// TestScheduledWakeup: a wakeup's prompt goes through the queue and comes
// back as a meta user record (Claude Code 2.1.308, recorded 2026-11-02);
// it leaves the queue and starts a turn of its own.
func TestScheduledWakeup(t *testing.T) {
	lines := []string{
		`{"type":"system","subtype":"turn_duration","isMeta":false,"uuid":"a1","timestamp":"2026-11-02T04:07:24.308Z"}`,
		`{"type":"queue-operation","operation":"enqueue","timestamp":"2026-11-02T04:11:00.669Z","content":"check the build, then report"}`,
		`{"type":"queue-operation","operation":"dequeue","timestamp":"2026-11-02T04:11:00.703Z"}`,
		`{"type":"system","subtype":"scheduled_task_fire","isMeta":false,"parentUuid":"a1","uuid":"a2","timestamp":"2026-11-02T04:11:00.656Z","content":"Claude resuming /loop wakeup (Nov 2 12:11pm)"}`,
		`{"type":"user","isMeta":true,"promptSource":"system","turnOrigin":"scheduled","parentUuid":"a2","uuid":"a3","timestamp":"2026-11-02T04:11:00.721Z","message":{"role":"user","content":"check the build, then report"}}`,
		`{"type":"assistant","parentUuid":"a3","uuid":"a4","timestamp":"2026-11-02T04:11:14.565Z","message":{"role":"assistant","content":[{"type":"text","text":"The build passed."}]}}`,
	}
	p := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	batch, err := OpenTranscript(p, "", "").Read(1 << 30)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range batch.Items {
		s := it.Kind.String() + " " + it.NoticeKind + " " + it.Text
		if it.TurnStart {
			s += " (turn)"
		}
		if it.TurnEnd {
			s += "(end)"
		}
		got = append(got, s)
	}
	want := []string{
		"ITEM_KIND_MARKER  (end)",
		"ITEM_KIND_MARKER queue_add check the build, then report",
		"ITEM_KIND_MARKER queue_take check the build, then report",
		"ITEM_KIND_NOTICE wakeup check the build, then report (turn)",
		"ITEM_KIND_TEXT  The build passed.",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("items\n%s", strings.Join(got, "\n"))
	}
	if q, _ := (&Adapter{}).Queued(agent.QueueSource{Transcript: p}); len(q) != 0 {
		t.Fatalf("still queued: %q", q)
	}
}

func TestQueueScreens(t *testing.T) {
	a := &Adapter{}
	read := func(name string) string {
		b, err := os.ReadFile("testdata/screens/" + name + ".ansi.txt")
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	// Busy, three messages queued, the prompt box empty.
	st := ParseScreen(read("busy_queued"))
	if !a.QueueReady(st, "") {
		t.Fatalf("queued screen %+v", st)
	}
	// After Up: all three back in the box, one per line.
	st = ParseScreen(read("busy_queue_pulled"))
	if a.QueueReady(st, "") || st.Draft != "first queued: reply A\nsecond queued: reply B\nthird queued: reply C" || st.DraftLines != 3 {
		t.Fatalf("pulled screen %q %d", st.Draft, st.DraftLines)
	}
	// A fresh session's example is no queue.
	if a.QueueReady(ParseScreen(read("idle_fresh")), "") {
		t.Fatal("idle screen")
	}
}
