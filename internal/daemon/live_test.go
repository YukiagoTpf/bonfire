package daemon

import (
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

	// The answer reached the transcript: the same text on screen is done.
	r.env.mu.Lock()
	r.env.sessions["claude:s1"].answers++
	r.env.mu.Unlock()
	scan()
	if got := liveTexts(up); len(got) != 2 || got[1] != "" {
		t.Fatalf("after the transcript: %q", got)
	}
	r.host.setScreen("w1:p1", screenOf(t, "live_tool"))
	scan()
	if got := liveTexts(up); len(got) != 2 {
		t.Fatalf("a tool call sent %q", got)
	}

	// The next answer streams.
	r.host.setScreen("w1:p1", screenOf(t, "live_wrapped"))
	scan()
	if got := liveTexts(up); len(got) != 3 || got[2] != "sleep 12 已经开始跑了，大约 12 秒后结束，跑完我会告诉你。" {
		t.Fatalf("next answer: %q", got)
	}

	// Not working: nothing is being written, whatever the screen shows.
	r.host.setStatus("w1:p1", herdr.StatusIdle)
	r.env.Kick()
	waitFor(t, "idle", func() bool { return r.env.statusOfSession("claude:s1") == herdr.StatusIdle })
	scan()
	if got := liveTexts(up); len(got) != 4 || got[3] != "" {
		t.Fatalf("idle: %q", got)
	}

	// A watch the hub stops renewing lapses.
	r.host.setStatus("w1:p1", herdr.StatusWorking)
	r.host.setScreen("w1:p1", screenOf(t, "live_writing"))
	r.env.Kick()
	waitFor(t, "working", func() bool { return r.env.statusOfSession("claude:s1") == herdr.StatusWorking })
	lt.now = func() time.Time { return time.Now().Add(liveLease + time.Second) }
	scan()
	if got := liveTexts(up); len(got) != 4 {
		t.Fatalf("lapsed watch sent %q", got)
	}

	// Stopped by the hub.
	lt.now = time.Now
	lt.Watch(&pb.WatchLive{Session: s1, On: true})
	lt.Watch(&pb.WatchLive{Session: s1, On: false})
	scan()
	if got := liveTexts(up); len(got) != 4 {
		t.Fatalf("stopped watch sent %q", got)
	}
}
