package daemon

import (
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// liveTexts lists the texts sent, in order.
func liveTexts(up *fakeUplink) []string {
	var out []string
	for _, ev := range up.snapshot() {
		if l := ev.GetLiveTail(); l != nil {
			out = append(out, l.Text)
		}
	}
	return out
}

func TestLiveTails(t *testing.T) {
	r := newHookRig(t)
	up := &fakeUplink{}
	lt := NewLiveTails(r.env, nil)
	lt.SetUplink(up)
	scan := func() { lt.scan(r.ctx) }

	// Not watched: nothing is read.
	r.host.setScreen("w1:p1", screenOf(t, "live_writing"))
	scan()
	if got := liveTexts(up); len(got) != 0 {
		t.Fatalf("unwatched session sent %q", got)
	}

	// What is on screen at the first read may already be in the transcript;
	// it is sent once it grows.
	lt.Watch(&pb.WatchLive{Session: s1, On: true})
	scan()
	if got := liveTexts(up); len(got) != 0 {
		t.Fatalf("first read sent %q", got)
	}
	r.host.setScreen("w1:p1", screenOf(t, "live_writing_long"))
	scan()
	scan() // unchanged: not sent again
	got := liveTexts(up)
	if len(got) != 1 || len(got[0]) < 500 {
		t.Fatalf("sent %q", got)
	}
	if l := up.snapshot()[0].GetLiveTail(); l.GetSession().GetEnvId() != "native" || l.GetSession().GetSessionId() != "claude:s1" {
		t.Fatalf("session %v", l.GetSession())
	}

	// The answer reached the transcript, and the hub cleared it with the
	// answer: the same text on screen is done, and nothing more is sent.
	r.env.mu.Lock()
	r.env.sessions["claude:s1"].answers++
	r.env.mu.Unlock()
	scan()
	r.host.setScreen("w1:p1", screenOf(t, "live_tool"))
	scan()
	if got := liveTexts(up); len(got) != 1 {
		t.Fatalf("after the transcript: %q", got)
	}

	// The next answer streams.
	r.host.setScreen("w1:p1", screenOf(t, "live_wrapped"))
	scan()
	if got := liveTexts(up); len(got) != 2 || got[1] != "sleep 12 已经开始跑了，大约 12 秒后结束，跑完我会告诉你。" {
		t.Fatalf("next answer: %q", got)
	}

	// Not working: nothing is being written, whatever the screen shows.
	// The transcript gets a moment to bring the words before their end is
	// sent.
	r.host.setStatus("w1:p1", herdr.StatusIdle)
	r.env.Kick()
	waitFor(t, "idle", func() bool { return r.env.statusOfSession("claude:s1") == herdr.StatusIdle })
	scan()
	if got := liveTexts(up); len(got) != 2 {
		t.Fatalf("idle at once: %q", got)
	}
	lt.now = func() time.Time { return time.Now().Add(liveGoneGrace) }
	scan()
	if got := liveTexts(up); len(got) != 3 || got[2] != "" {
		t.Fatalf("idle: %q", got)
	}

	// A watch the hub stops renewing lapses.
	r.host.setStatus("w1:p1", herdr.StatusWorking)
	r.host.setScreen("w1:p1", screenOf(t, "live_writing"))
	r.env.Kick()
	waitFor(t, "working", func() bool { return r.env.statusOfSession("claude:s1") == herdr.StatusWorking })
	lt.now = func() time.Time { return time.Now().Add(liveLease + time.Second) }
	scan()
	if got := liveTexts(up); len(got) != 3 {
		t.Fatalf("lapsed watch sent %q", got)
	}

	// Stopped by the hub.
	lt.now = time.Now
	lt.Watch(&pb.WatchLive{Session: s1, On: true})
	lt.Watch(&pb.WatchLive{Session: s1, On: false})
	scan()
	if got := liveTexts(up); len(got) != 3 {
		t.Fatalf("stopped watch sent %q", got)
	}
}

// An answer taller than the screen goes on being sent after its head
// scrolls off.
func TestLiveTailsTallAnswer(t *testing.T) {
	r := newHookRig(t)
	up := &fakeUplink{}
	lt := NewLiveTails(r.env, nil)
	lt.SetUplink(up)
	lt.Watch(&pb.WatchLive{Session: s1, On: true})
	for _, n := range []string{"live_tall_0", "live_tall_1", "live_tall_2", "live_tall_3"} {
		r.host.setScreen("w1:p1", screenOf(t, n))
		lt.scan(r.ctx)
	}
	got := liveTexts(up) // the first read counts as done
	if len(got) != 3 || !(len(got[0]) < len(got[1]) && len(got[1]) < len(got[2])) || !strings.HasPrefix(got[2], got[0][:300]) {
		t.Fatalf("sent %d texts: %q", len(got), got)
	}
}

// A mode switched on the computer (Shift+Tab) goes out while someone has
// the session open, before the transcript says it.
func TestLiveTailsMode(t *testing.T) {
	r := newHookRig(t)
	up := &fakeUplink{}
	lt := NewLiveTails(r.env, nil)
	lt.SetUplink(up)
	r.host.setStatus("w1:p1", herdr.StatusIdle)
	r.env.Kick()
	waitFor(t, "idle", func() bool { return r.env.statusOfSession("claude:s1") == herdr.StatusIdle })
	lt.Watch(&pb.WatchLive{Session: s1, On: true})

	noted := func() string {
		r.env.mu.Lock()
		defer r.env.mu.Unlock()
		return r.env.sessions["claude:s1"].meta.GetPermissionMode()
	}
	r.host.setScreen("w1:p1", screenOf(t, "mode_manual"))
	lt.scan(r.ctx)
	if got := noted(); got != "default" {
		t.Fatalf("first read: %q", got)
	}
	r.host.setScreen("w1:p1", screenOf(t, "mode_accept"))
	lt.scan(r.ctx)
	if got := noted(); got != "acceptEdits" {
		t.Fatalf("after Shift+Tab on the computer: %q", got)
	}
}

// While it waits, the next message Claude suggests goes out with the live
// tail, and goes away once the box is used.
func TestLiveTailsSuggestion(t *testing.T) {
	r := newHookRig(t)
	up := &fakeUplink{}
	lt := NewLiveTails(r.env, nil)
	lt.SetUplink(up)
	r.host.setStatus("w1:p1", herdr.StatusIdle)
	r.env.Kick()
	waitFor(t, "idle", func() bool { return r.env.statusOfSession("claude:s1") == herdr.StatusIdle })
	lt.Watch(&pb.WatchLive{Session: s1, On: true})

	suggestions := func() []string {
		var out []string
		for _, ev := range up.snapshot() {
			if l := ev.GetLiveTail(); l != nil {
				out = append(out, l.Suggestion)
			}
		}
		return out
	}
	r.host.setScreen("w1:p1", screenOf(t, "idle_suggestion"))
	lt.scan(r.ctx)
	lt.scan(r.ctx) // unchanged: not sent again
	if got := suggestions(); len(got) != 1 || got[0] != "run the tests again" {
		t.Fatalf("suggested: %q", got)
	}
	r.host.setScreen("w1:p1", screenOf(t, "idle_draft"))
	lt.scan(r.ctx)
	if got := suggestions(); len(got) != 2 || got[1] != "" {
		t.Fatalf("after typing: %q", got)
	}
}
