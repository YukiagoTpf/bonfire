package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// fakePicker answers from a table, by title, and records what it was
// asked.
type fakePicker struct {
	mu      sync.Mutex
	answers map[string]string
	err     error
	asked   []string // "title|first prompt"
}

func (f *fakePicker) PickEmoji(_ context.Context, title, firstPrompt string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, title+"|"+firstPrompt)
	if f.err != nil {
		return "", f.err
	}
	if a, ok := f.answers[title]; ok {
		return a, nil
	}
	return "🧩", nil
}

func (f *fakePicker) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.asked)
}

type emojiRig struct {
	*Emojis
	picker *fakePicker
	clock  *fakeClock
}

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newEmojiRig(t *testing.T, file string) *emojiRig {
	t.Helper()
	p := &fakePicker{answers: map[string]string{}}
	c := &fakeClock{t: time.UnixMilli(1_800_000_000_000)}
	e := NewEmojis(p, file, nil)
	e.now = c.now
	return &emojiRig{Emojis: e, picker: p, clock: c}
}

// settle reports a title now and once it has held, as reconciles would.
func (r *emojiRig) settle(title, prompt string) string {
	r.For(title, prompt)
	r.clock.add(emojiSettle)
	return r.For(title, prompt)
}

// runOnce picks for what waits, as Run does.
func (r *emojiRig) runOnce() {
	for {
		title, prompt, ok := r.next()
		if !ok {
			return
		}
		r.pick(context.Background(), title, prompt)
	}
}

func TestEmojisPickOncePerTitle(t *testing.T) {
	file := filepath.Join(t.TempDir(), "emoji.json")
	r := newEmojiRig(t, file)
	r.picker.answers["Fix the login outage"] = "🚨\n"
	picked := 0
	r.onPick = func() { picked++ }

	if e := r.For("Fix the login outage", ""); e != "" {
		t.Fatalf("no pick yet, got %q", e)
	}
	r.runOnce()
	if n := len(r.picker.calls()); n != 0 {
		t.Fatalf("a title that has not held yet was picked for (%d calls)", n)
	}
	r.clock.add(emojiSettle)
	r.For("Fix the login outage", "the login page 500s for everyone")
	r.runOnce()
	if got := r.For("Fix the login outage", ""); got != "🚨" || picked != 1 {
		t.Fatalf("picked %q, onPick %d", got, picked)
	}
	if calls := r.picker.calls(); len(calls) != 1 || calls[0] != "Fix the login outage|the login page 500s for everyone" {
		t.Fatalf("asked %q", calls)
	}
	// Another session with the same title, and the same session later:
	// no second call.
	r.settle("Fix the login outage", "")
	r.runOnce()
	if n := len(r.picker.calls()); n != 1 {
		t.Fatalf("the same title was asked %d times", n)
	}

	// Kept across a restart.
	again := newEmojiRig(t, file)
	if got := again.For("Fix the login outage", ""); got != "🚨" {
		t.Fatalf("after a restart %q", got)
	}
	if b, err := os.ReadFile(file); err != nil || !strings.Contains(string(b), "🚨") {
		t.Fatalf("kept %s %v", b, err)
	}
}

func TestEmojisSkipTitlesThatDoNotHold(t *testing.T) {
	r := newEmojiRig(t, "")
	// A title that changes again within seconds is not asked about.
	r.For("Fix", "")
	r.clock.add(2 * time.Second)
	r.For("Fix the", "")
	r.clock.add(2 * time.Second)
	r.settle("Fix the typo in README", "")
	r.runOnce()
	if calls := r.picker.calls(); len(calls) != 1 || calls[0] != "Fix the typo in README|" {
		t.Fatalf("asked %q", calls)
	}
	r.clock.add(emojiForget + time.Second)
	r.runOnce()
	if len(r.wants) != 0 {
		t.Fatalf("titles nobody reports any more still wait: %v", r.wants)
	}
	if r.For("", "") != "" || len(r.wants) != 0 {
		t.Fatal("an empty title waits")
	}
}

func TestEmojisBadAnswersAndFailures(t *testing.T) {
	r := newEmojiRig(t, "")
	r.picker.answers["Refactor the layout"] = "🧩 refactor"
	r.settle("Refactor the layout", "")
	r.runOnce()
	if got := r.For("Refactor the layout", ""); got != "" {
		t.Fatalf("an answer that is not one emoji was taken: %q", got)
	}
	// Not asked again soon, but other titles are.
	r.settle("Refactor the layout", "")
	r.settle("Run the benchmarks", "")
	r.runOnce()
	if calls := r.picker.calls(); len(calls) != 2 || !strings.HasPrefix(calls[1], "Run the benchmarks|") {
		t.Fatalf("asked %q", calls)
	}
	r.clock.add(emojiRetry)
	r.picker.answers["Refactor the layout"] = "🧩"
	r.settle("Refactor the layout", "")
	r.runOnce()
	if got := r.For("Refactor the layout", ""); got != "🧩" {
		t.Fatalf("after the retry %q", got)
	}

	// A failed call stops all calls for a while.
	r.picker.err = errors.New("not logged in")
	r.settle("Bump the version", "")
	r.runOnce()
	r.picker.err = nil
	r.settle("Write the changelog", "")
	r.runOnce()
	if n := len(r.picker.calls()); n != 4 {
		t.Fatalf("calls during the pause: %d", n-4)
	}
	r.clock.add(emojiPause)
	r.settle("Write the changelog", "")
	r.runOnce()
	if got := r.For("Write the changelog", ""); got != "🧩" {
		t.Fatalf("after the pause %q", got)
	}
}

func TestEmojisCallsPerHour(t *testing.T) {
	r := newEmojiRig(t, "")
	for i := range emojiPerHour + 5 {
		r.For(fmt.Sprintf("task %d", i), "")
	}
	r.clock.add(emojiSettle)
	for i := range emojiPerHour + 5 {
		r.For(fmt.Sprintf("task %d", i), "")
	}
	r.runOnce()
	if n := len(r.picker.calls()); n != emojiPerHour {
		t.Fatalf("%d calls in an hour", n)
	}
	r.clock.add(time.Hour)
	for i := range emojiPerHour + 5 {
		r.For(fmt.Sprintf("task %d", i), "")
	}
	r.runOnce()
	if n := len(r.picker.calls()); n != emojiPerHour+5 {
		t.Fatalf("%d calls after an hour", n)
	}
	// The oldest picks go past the limit.
	for i := range emojiKeep {
		r.clock.add(time.Millisecond)
		r.pick(context.Background(), fmt.Sprintf("more %d", i), "")
	}
	if len(r.picked) != emojiKeep || r.For("task 0", "") != "" || r.For(fmt.Sprintf("more %d", emojiKeep-1), "") != "🧩" {
		t.Fatalf("kept %d", len(r.picked))
	}
}

func TestEmojiQuestion(t *testing.T) {
	q := emojiQuestion("Fix the login outage", "the login page\n500s for everyone")
	if !strings.Contains(q, "只回一个 emoji") || !strings.Contains(q, "任务：Fix the login outage") ||
		!strings.Contains(q, "用户的第一句话：the login page 500s for everyone") {
		t.Fatalf("question %q", q)
	}
	// Codex's title is its first message: not twice.
	if q := emojiQuestion("Add a dark mode toggle to settings…", "Add a dark mode toggle to settings and the menu"); strings.Contains(q, "第一句话") {
		t.Fatalf("question %q", q)
	}
	long := strings.Repeat("长", 1000)
	if q := emojiQuestion(long, long); len([]rune(q)) > emojiTitleChars+emojiPromptChars+100 {
		t.Fatalf("question of %d characters", len([]rune(q)))
	}
}

// The environment reports a session with the emoji picked for its title,
// asked with its first message.
func TestEnvReportsTaskEmoji(t *testing.T) {
	cfg, _, _ := claudeSetup(t, 0)
	env, _, ctx := newTestEnv(t, cfg)
	p := &fakePicker{answers: map[string]string{"Spike marker file touch": "🧪"}}
	emojis := NewEmojis(p, "", nil)
	emojis.settle, emojis.tick = 0, 20*time.Millisecond
	emojis.onPick = env.Kick
	env.mu.Lock()
	env.emojis = emojis
	env.mu.Unlock()
	go emojis.Run(ctx)
	up := &fakeUplink{}
	if err := env.Attach(ctx, up, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the emoji in a report", func() bool {
		for _, ev := range up.snapshot() {
			if r := ev.GetSessionsReport(); r != nil && len(r.Sessions) == 1 && r.Sessions[0].Emoji == "🧪" {
				return true
			}
		}
		return false
	})
	if calls := p.calls(); len(calls) != 1 || calls[0] != "Spike marker file touch|Use the Bash tool to run exactly: touch spike-marker.txt — then say done." {
		t.Fatalf("asked %q", calls)
	}
	// Reports before the title came had no emoji to give.
	first := (*pb.DaemonSession)(nil)
	for _, ev := range up.snapshot() {
		if r := ev.GetSessionsReport(); r != nil && len(r.Sessions) == 1 {
			first = r.Sessions[0]
			break
		}
	}
	if first.GetTitle() != "Spike marker file touch" && first.GetEmoji() != "" {
		t.Fatalf("first report %v", first)
	}
}

// A stand-in claude: it checks what it is run with and answers.
func TestClaudeEmojiPicker(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in is a shell script")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "claude")
	seen := filepath.Join(dir, "seen")
	script := `#!/bin/sh
{ pwd; for a in "$@"; do printf '[%s]\n' "$a"; done; cat; } > "` + seen + `"
case "$*" in *fail*) echo "not logged in" >&2; exit 1;; esac
printf '🧩\n'
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(dir, "run", "emoji")
	p := &ClaudeEmojiPicker{Path: bin, Dir: work}
	got, err := p.PickEmoji(context.Background(), "Refactor the layout", "split the home page")
	if err != nil || strings.TrimSpace(got) != "🧩" {
		t.Fatalf("pick %q %v", got, err)
	}
	b, _ := os.ReadFile(seen)
	lines := strings.Split(string(b), "\n")
	settings := filepath.Join(work, "settings.json")
	wantArgs := "[-p] [--no-session-persistence] [--model] [haiku] [--tools] [] [--settings] [" + settings + "]"
	if real, _ := filepath.EvalSymlinks(work); len(lines) < 9 || (lines[0] != work && lines[0] != real) || strings.Join(lines[1:9], " ") != wantArgs {
		t.Fatalf("ran as\n%s", b)
	}
	if !strings.Contains(string(b), "任务：Refactor the layout") || !strings.Contains(string(b), "第一句话：split the home page") {
		t.Fatalf("asked\n%s", b)
	}
	if s, _ := os.ReadFile(settings); string(s) != claudeEmojiSettings {
		t.Fatalf("settings %q", s)
	}

	p.Dir = filepath.Join(dir, "fail")
	if _, err := p.PickEmoji(context.Background(), "x", ""); err == nil || !strings.Contains(err.Error(), "not logged in") {
		t.Fatalf("a failing claude: %v", err)
	}
}
