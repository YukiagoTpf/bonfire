package codex

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/agent"
)

func screenFile(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/screens/" + name + ".ansi.txt")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// fakeDriver plays a pane: keys and commands change the screen.
type fakeDriver struct {
	screens map[string]string
	cur     string
	sent    []string
	on      func(d *fakeDriver, key string)
}

func (d *fakeDriver) Command(_ context.Context, text string) error {
	d.sent = append(d.sent, "cmd "+text)
	if d.on != nil {
		d.on(d, text)
	}
	return nil
}

func (d *fakeDriver) Keys(_ context.Context, keys ...string) error {
	for _, k := range keys {
		d.sent = append(d.sent, k)
		if d.on != nil {
			d.on(d, k)
		}
	}
	return nil
}

func (d *fakeDriver) Screen(context.Context) (string, error) { return d.screens[d.cur], nil }

// Codex 0.166 browsing its transcript (recorded in a test pane,
// 2026-11-03): the latest prompt in reverse video.
func TestBrowsed(t *testing.T) {
	sel, ok := browsed(screenFile(t, "backtrack"))
	if !ok || sel.text != "Start the shell command `sleep 300 && echo late` as a background terminal: do not wait for it to finish. Reply started right away." {
		t.Fatalf("selected %+v %v", sel, ok)
	}
	if _, ok := browsed(screenFile(t, "backtrack_primed")); ok {
		t.Fatal("primed is not browsing")
	}
	if !promptMatches("Run the shell command `sleep 40", "Run the shell command `sleep 40 && echo first`") || promptMatches("Run", "Run it") {
		t.Fatal("matching")
	}
}

func TestRewindTo(t *testing.T) {
	browse := screenFile(t, "backtrack")
	latest := "Start the shell command `sleep 300 && echo late` as a background terminal: do not wait for it to finish. Reply started right away."
	// One prompt back: the same screen with an older prompt reversed.
	older := strings.Replace(browse, "\x1b[7m", "", 1)
	older = strings.Replace(older, "› \x1b[0m\x1b[48;2;74;74;74msteer six", "› \x1b[0m\x1b[7m\x1b[48;2;74;74;74msteer six", 1)
	d := &fakeDriver{
		screens: map[string]string{"idle": screenFile(t, "idle_fresh"), "primed": screenFile(t, "backtrack_primed"),
			"browse": browse, "older": older, "done": screenFile(t, "backtrack_done")},
		cur: "idle",
	}
	d.on = func(d *fakeDriver, k string) {
		switch {
		case k == "esc" && d.cur == "idle":
			d.cur = "primed"
		case k == "esc" && d.cur == "primed":
			d.cur = "browse"
		case k == "esc":
			d.cur = "idle"
		case k == "left" && d.cur == "browse":
			d.cur = "older"
		case k == "enter":
			d.cur = "done"
		}
	}
	if err := (&Adapter{}).RewindTo(context.Background(), d, latest, 0); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(d.sent, []string{"esc", "esc", "enter"}) {
		t.Fatalf("sent %q", d.sent)
	}
	// Not there: back at the oldest, browsing is left.
	d.cur, d.sent = "idle", nil
	if err := (&Adapter{}).RewindTo(context.Background(), d, "never said this", 0); !errors.Is(err, agent.ErrNoSuchMessage) {
		t.Fatalf("not there: %v", err)
	}
	if !slices.Equal(d.sent, []string{"esc", "esc", "left", "left", "esc"}) || d.cur != "idle" {
		t.Fatalf("sent %q, at %s", d.sent, d.cur)
	}
}

func TestSendQueued(t *testing.T) {
	d := &fakeDriver{screens: map[string]string{"steer": screenFile(t, "busy_steer"), "queued": screenFile(t, "busy_queued")}, cur: "steer"}
	d.on = func(d *fakeDriver, k string) {
		if k == "esc" {
			d.cur = "queued" // the steers went in
		}
	}
	if err := (&Adapter{}).SendQueued(context.Background(), d); err != nil || !slices.Equal(d.sent, []string{"esc"}) {
		t.Fatalf("send now: %v %q", err, d.sent)
	}
	// Only follow-ups wait (Tab): Esc would just stop the turn.
	d.sent = nil
	if err := (&Adapter{}).SendQueued(context.Background(), d); !errors.Is(err, agent.ErrNothingQueued) || len(d.sent) != 0 {
		t.Fatalf("nothing to send: %v %q", err, d.sent)
	}
}

func TestStopAllBackground(t *testing.T) {
	d := &fakeDriver{screens: map[string]string{"idle": screenFile(t, "idle_fresh"), "stopped": screenFile(t, "stop_all")}, cur: "idle"}
	d.on = func(d *fakeDriver, k string) {
		if k == "/stop" {
			d.cur = "stopped"
		}
	}
	if err := (&Adapter{}).StopAllBackground(context.Background(), d); err != nil || !slices.Equal(d.sent, []string{"cmd /stop"}) {
		t.Fatalf("stop: %v %q", err, d.sent)
	}
}
