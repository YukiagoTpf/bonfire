package daemon

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	"github.com/YukiagoTpf/bonfire/internal/sysproc"
)

// Task emoji (docs/layout.md §5, docs/protocol.md §5.2): once a session
// has a title, and again when it gets another, the daemon asks this
// computer's Claude in a one-off call which emoji fits the task. One call
// at a time, a few an hour, and once per title: picks are kept by title,
// across restarts too. The hub keeps the last pick a session got.

const (
	// A title is picked for once it has held this long: one that changes
	// again soon is not worth a call.
	emojiSettle = 10 * time.Second
	// A title no session has reported for this long is not wanted any more.
	emojiForget = 2 * time.Minute
	// How often waiting titles are looked at.
	emojiTick = 5 * time.Second
	// Calls in an hour, at most.
	emojiPerHour = 20
	// After a call failed, none for this long: Claude may be logged out or
	// out of quota.
	emojiPause = 10 * time.Minute
	// A title whose pick failed is tried again after this.
	emojiRetry = time.Hour
	// Picks kept, the oldest dropped first.
	emojiKeep        = 500
	emojiCallTimeout = 90 * time.Second
	// How much of the title and of the first message go with the question,
	// in characters.
	emojiTitleChars  = 200
	emojiPromptChars = 300
)

// EmojiPicker picks a task emoji for a session from its title and, when
// known, its first message. The answer is checked by the caller.
type EmojiPicker interface {
	PickEmoji(ctx context.Context, title, firstPrompt string) (string, error)
}

// Emojis keeps the emoji picked for each session title and picks new ones
// in the background (Run).
type Emojis struct {
	picker EmojiPicker
	file   string // picks kept here; "" keeps them in memory
	log    *slog.Logger
	now    func() time.Time
	settle time.Duration
	tick   time.Duration
	wake   chan struct{}
	// Called after a pick, so the sessions are reported with it.
	onPick func()

	mu     sync.Mutex
	picked map[string]emojiPick
	wants  map[string]*emojiWant
	failed map[string]time.Time
	calls  []time.Time // in the last hour
	pause  time.Time
}

type emojiPick struct {
	Emoji string `json:"emoji"`
	AtMs  int64  `json:"at_ms"`
}

// emojiWant is a title waiting for its pick: when a session first and
// last reported it, and the session's first message.
type emojiWant struct {
	first, last time.Time
	prompt      string
}

// NewEmojis picks with picker, keeping the picks in file.
func NewEmojis(picker EmojiPicker, file string, log *slog.Logger) *Emojis {
	if log == nil {
		log = slog.Default()
	}
	e := &Emojis{
		picker: picker, file: file, log: log, now: time.Now, settle: emojiSettle, tick: emojiTick,
		wake:   make(chan struct{}, 1),
		picked: map[string]emojiPick{}, wants: map[string]*emojiWant{}, failed: map[string]time.Time{},
	}
	if file != "" {
		if b, err := os.ReadFile(file); err == nil {
			var kept map[string]emojiPick
			if json.Unmarshal(b, &kept) == nil {
				for title, p := range kept {
					if protocol.ValidEmoji(p.Emoji) {
						e.picked[title] = p
					}
				}
			}
		}
	}
	return e
}

// For returns the emoji picked for a session's title, or "" while there
// is none; then the title waits for one. firstPrompt is the session's
// first message, if known. The caller may hold the Env's lock.
func (e *Emojis) For(title, firstPrompt string) string {
	title = strings.TrimSpace(title)
	if e == nil || title == "" {
		return ""
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if p, ok := e.picked[title]; ok {
		return p.Emoji
	}
	now := e.now()
	w := e.wants[title]
	if w == nil {
		w = &emojiWant{first: now}
		e.wants[title] = w
	}
	w.last = now
	if firstPrompt != "" {
		w.prompt = firstPrompt
	}
	if now.Sub(w.first) >= e.settle {
		select {
		case e.wake <- struct{}{}:
		default:
		}
	}
	return ""
}

// Run picks for the titles waiting, one at a time, until ctx ends.
func (e *Emojis) Run(ctx context.Context) {
	t := time.NewTicker(e.tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-e.wake:
		case <-t.C:
		}
		for ctx.Err() == nil {
			title, prompt, ok := e.next()
			if !ok {
				break
			}
			e.pick(ctx, title, prompt)
		}
	}
}

// next takes the title that has waited longest, if the hour's calls allow
// one.
func (e *Emojis) next() (title, prompt string, ok bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.now()
	for t, w := range e.wants {
		if _, done := e.picked[t]; done || now.Sub(w.last) > emojiForget {
			delete(e.wants, t)
		}
	}
	if now.Before(e.pause) {
		return "", "", false
	}
	e.calls = slices.DeleteFunc(e.calls, func(at time.Time) bool { return now.Sub(at) >= time.Hour })
	if len(e.calls) >= emojiPerHour {
		return "", "", false
	}
	var first time.Time
	for t, w := range e.wants {
		if at, bad := e.failed[t]; bad && now.Sub(at) < emojiRetry {
			continue
		}
		// It held: it is still reported a while after it came.
		if w.last.Sub(w.first) < e.settle {
			continue
		}
		if title == "" || w.first.Before(first) {
			title, first = t, w.first
		}
	}
	if title == "" {
		return "", "", false
	}
	prompt = e.wants[title].prompt
	delete(e.wants, title)
	e.calls = append(e.calls, now)
	return title, prompt, true
}

func (e *Emojis) pick(ctx context.Context, title, prompt string) {
	ctx, cancel := context.WithTimeout(ctx, emojiCallTimeout)
	defer cancel()
	start := e.now()
	got, err := e.picker.PickEmoji(ctx, title, prompt)
	got = strings.TrimSpace(got)
	e.mu.Lock()
	switch {
	case err != nil:
		e.failed[title] = e.now()
		e.pause = e.now().Add(emojiPause)
		e.mu.Unlock()
		e.log.Info("picking a task emoji failed", "err", err)
		return
	case !protocol.ValidEmoji(got):
		e.failed[title] = e.now()
		e.mu.Unlock()
		e.log.Info("the task emoji answer is not one emoji", "answer", clipChars(got, 40))
		return
	}
	delete(e.failed, title)
	e.picked[title] = emojiPick{Emoji: got, AtMs: e.now().UnixMilli()}
	if len(e.picked) > emojiKeep {
		titles := slices.Collect(maps.Keys(e.picked))
		slices.SortFunc(titles, func(a, b string) int { return cmp.Compare(e.picked[a].AtMs, e.picked[b].AtMs) })
		for _, t := range titles[:len(titles)-emojiKeep] {
			delete(e.picked, t)
		}
	}
	var kept []byte
	if e.file != "" {
		kept, _ = json.Marshal(e.picked)
	}
	e.mu.Unlock()
	if kept != nil {
		if err := os.WriteFile(e.file, kept, 0o600); err != nil {
			e.log.Debug("task emoji not kept", "err", err)
		}
	}
	e.log.Debug("task emoji picked", "emoji", got, "took", e.now().Sub(start).Round(time.Millisecond))
	if e.onPick != nil {
		e.onPick()
	}
}

// emojiQuestion is what Claude is asked.
func emojiQuestion(title, firstPrompt string) string {
	title = clipChars(oneLine(title), emojiTitleChars)
	var b strings.Builder
	b.WriteString("给这个编程任务挑一个最贴切的 emoji，只回一个 emoji，不要别的字。要体现任务的轻松或紧张程度。\n任务：")
	b.WriteString(title)
	// Codex's title is its first message already.
	if p := clipChars(oneLine(firstPrompt), emojiPromptChars); p != "" && !strings.HasPrefix(p, strings.TrimRight(title, "…. ")) {
		b.WriteString("\n用户的第一句话：")
		b.WriteString(p)
	}
	return b.String()
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// clipChars cuts s to n characters, marking the cut.
func clipChars(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// ClaudeEmojiPicker asks Claude Code once: its small model, no tools, no
// session left behind, hooks off. It runs in a directory of Bonfire's
// own, never in a project: Claude keeps a little state for every
// directory it runs in.
type ClaudeEmojiPicker struct {
	// The claude executable (findClaude).
	Path string
	Dir  string
}

// claudeEmojiSettings turns the user's hooks off for these calls: they
// would notify, or tell herdr of a session that is not there.
const claudeEmojiSettings = `{"disableAllHooks": true}` + "\n"

func (c *ClaudeEmojiPicker) PickEmoji(ctx context.Context, title, firstPrompt string) (string, error) {
	return askClaudeOnce(ctx, c.Path, c.Dir, emojiQuestion(title, firstPrompt))
}

// askClaudeOnce runs one question through claude -p in dir, a directory
// of Bonfire's own, with the user's hooks off, and returns the start of
// the answer.
func askClaudeOnce(ctx context.Context, bin, dir, question string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	settings := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(settings, []byte(claudeEmojiSettings), 0o600); err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, bin, claudeEmojiArgs(settings)...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(question)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &capped{b: &out, max: 8 << 10}, &capped{b: &errOut, max: 4 << 10}
	cmd.WaitDelay = 5 * time.Second
	sysproc.HideWindow(cmd)
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(errOut.String()); msg != "" {
			return "", fmt.Errorf("claude: %w: %s", err, clipChars(oneLine(msg), 200))
		}
		return "", fmt.Errorf("claude: %w", err)
	}
	return out.String(), nil
}

// claudeEmojiArgs is the command line of a pick, the question on stdin.
func claudeEmojiArgs(settings string) []string {
	return []string{"-p", "--no-session-persistence", "--model", "haiku", "--tools", "", "--settings", settings}
}

// capped keeps the start of a stream.
type capped struct {
	b   *bytes.Buffer
	max int
}

func (w *capped) Write(p []byte) (int, error) {
	if room := w.max - w.b.Len(); room > 0 {
		w.b.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

// errNoClaude: Claude Code is not on this computer.
var errNoClaude = errors.New("claude not found")

// findClaude locates Claude Code: on PATH, else where its installers put
// it (services start with a minimal PATH).
func findClaude() (string, error) {
	if p, err := exec.LookPath("claude"); err == nil {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", errNoClaude
	}
	names := []string{"claude"}
	dirs := []string{filepath.Join(home, ".local", "bin"), filepath.Join(home, ".claude", "local")}
	if runtime.GOOS == "windows" {
		names = []string{"claude.exe", "claude.cmd"}
		if appData := os.Getenv("APPDATA"); appData != "" {
			dirs = append(dirs, filepath.Join(appData, "npm"))
		}
	} else {
		dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin", "/usr/bin")
	}
	for _, d := range dirs {
		for _, n := range names {
			p := filepath.Join(d, n)
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p, nil
			}
		}
	}
	return "", errNoClaude
}
