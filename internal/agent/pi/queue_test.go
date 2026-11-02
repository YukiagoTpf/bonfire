package pi

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/agent"
)

// screens plays a pane: keys and commands change the screen.
type screens struct {
	by   map[string]string
	cur  string
	sent []string
	on   func(s *screens, key string)
}

func (s *screens) Command(_ context.Context, text string) error {
	s.sent = append(s.sent, "cmd "+text)
	if s.on != nil {
		s.on(s, text)
	}
	return nil
}

func (s *screens) Keys(_ context.Context, keys ...string) error {
	for _, k := range keys {
		s.sent = append(s.sent, k)
		if s.on != nil {
			s.on(s, k)
		}
	}
	return nil
}

func (s *screens) Screen(context.Context) (string, error) { return s.by[s.cur], nil }

// Pi 1.4's queue above the editor (recorded in a test pane, 2026-11-03).
func TestQueueShown(t *testing.T) {
	q := queueShown(recorded(t, "busy_queued"))
	want := []queued{{text: "steer one: also say hi"}, {text: "steer three: and count them"}, {followUp: true, text: "followup two: then list files"}}
	if !slices.Equal(q, want) {
		t.Fatalf("queue %+v", q)
	}
	a := &Adapter{}
	if st := ParseScreen(recorded(t, "busy_queued")); !a.QueueReady(st, recorded(t, "busy_queued")) {
		t.Fatalf("ready %+v", st)
	}
	if a.QueueReady(ParseScreen(recorded(t, "idle_fresh")), recorded(t, "idle_fresh")) {
		t.Fatal("nothing queued")
	}

	// In full: what Bonfire typed. A follow-up (Alt+Enter on the computer)
	// is not known in full.
	steering := recorded(t, "busy_steering")
	got, err := a.Queued(agent.QueueSource{Screen: steering, Typed: []string{"older", "steer one: also say hi"}})
	if err != nil || !slices.Equal(got, []string{"steer one: also say hi"}) {
		t.Fatalf("queued %q %v", got, err)
	}
	if _, err := a.Queued(agent.QueueSource{Screen: steering}); err == nil {
		t.Fatal("typed on the computer: not known in full")
	}
	if _, err := a.Queued(agent.QueueSource{Screen: recorded(t, "busy_queued"), Typed: []string{"steer one: also say hi", "steer three: and count them"}}); err == nil {
		t.Fatal("a follow-up: not known in full")
	}
	if !previewOf("a long message\nwith more", "a long me...") || previewOf("other", "a long me...") {
		t.Fatal("preview")
	}
	if !slices.Equal((&Adapter{WindowsKeys: true}).PullQueueKeys(), []string{"alt+q"}) {
		t.Fatal("Windows keys")
	}
}

func TestSendQueuedPi(t *testing.T) {
	s := &screens{by: map[string]string{"queued": recorded(t, "busy_steering"), "pulled": recorded(t, "tree_done"), "idle": recorded(t, "idle_fresh")}, cur: "queued"}
	s.on = func(s *screens, k string) {
		switch k {
		case "esc":
			s.cur = "pulled" // stopped, the queue in the editor
		case "enter":
			s.cur = "idle"
		}
	}
	if err := (&Adapter{}).SendQueued(context.Background(), s); err != nil || !slices.Equal(s.sent, []string{"esc", "enter"}) {
		t.Fatalf("send now: %v %q", err, s.sent)
	}
	s.cur, s.sent = "idle", nil
	if err := (&Adapter{}).SendQueued(context.Background(), s); !errors.Is(err, agent.ErrNothingQueued) || len(s.sent) != 0 {
		t.Fatalf("nothing queued: %v %q", err, s.sent)
	}
}

func TestRewindToPi(t *testing.T) {
	s := &screens{by: map[string]string{"idle": recorded(t, "idle_fresh"), "tree": recorded(t, "tree"), "user": recorded(t, "tree_user"),
		"summary": recorded(t, "tree_summary"), "done": recorded(t, "tree_done")}, cur: "idle"}
	s.on = func(s *screens, k string) {
		switch {
		case k == "/tree":
			s.cur = "tree"
		case k == "ctrl+u" && s.cur == "tree":
			s.cur = "user" // (2/3), on "Reply with the word plum."
		case k == "enter" && s.cur == "user":
			s.cur = "summary"
		case k == "enter" && s.cur == "summary":
			s.cur = "done"
		case k == "esc":
			s.cur = "idle"
		}
	}
	if err := (&Adapter{}).RewindTo(context.Background(), s, "Reply with the word plum.", 0); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.sent, []string{"cmd /tree", "ctrl+u", "enter", "enter"}) {
		t.Fatalf("sent %q", s.sent)
	}
	// Not on the active branch: closed again.
	s.cur, s.sent = "idle", nil
	s.on = func(s *screens, k string) {
		switch {
		case k == "/tree":
			s.cur = "user"
		case k == "up":
			// The top: (1/3) does not move further in this test.
		case k == "esc":
			s.cur = "idle"
		}
	}
	if err := (&Adapter{}).RewindTo(context.Background(), s, "never said this", 0); !errors.Is(err, agent.ErrNoSuchMessage) {
		t.Fatalf("not there: %v", err)
	}
	if last := s.sent[len(s.sent)-1]; last != "esc" || s.cur != "idle" {
		t.Fatalf("sent %q", s.sent)
	}
}
