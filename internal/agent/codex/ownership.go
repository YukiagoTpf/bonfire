package codex

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	"github.com/YukiagoTpf/bonfire/internal/screen"
)

var threadFooter = regexp.MustCompile(`^  ([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}) *$`)

// IdentifyVisible reads the dedicated thread-id footer rendered by the TUI
// in this pane. A hook run by the shared app-server describes its thread
// but inherits the server's pane, which can be a different one.
func (a *Adapter) IdentifyVisible(pane *herdr.Pane, info *herdr.ProcessInfo, ansi string) *agent.Identity {
	pid := CodexPID(info)
	if pid <= 1 || pane.Agent != "codex" || pane.Scroll != nil && pane.Scroll.OffsetFromBottom != 0 {
		return nil
	}
	id := displayedThread(ansi)
	if id == "" || !a.PaneIdentityConfigured() {
		return nil
	}
	cwd := pane.ForegroundCwd
	if cwd == "" {
		cwd = pane.Cwd
	}
	path, err := FindTranscript(a.Home, id)
	if err == nil {
		m, err := readMeta(path)
		if err != nil || m.ID != id {
			return nil
		}
		cwd = m.Cwd
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil
	}
	// The TUI already knows its ID before Codex creates the rollout.
	return &agent.Identity{SessionID: id, PID: pid, Cwd: cwd, Transcript: path, PaneVerified: true}
}

type footerConfigCache struct {
	mu      sync.Mutex
	path    string
	modTime time.Time
	size    int64
	enabled bool
}

// PaneIdentityConfigured requires the dedicated native ID because a plain
// UUID can also be a user-assigned thread title.
func (a *Adapter) PaneIdentityConfigured() bool {
	if a.Home == "" {
		return false
	}
	path := filepath.Join(a.Home, "config.toml")
	cache := &a.footerConfig
	cache.mu.Lock()
	defer cache.mu.Unlock()
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		cache.path, cache.enabled = "", false
		return false
	}
	if path == cache.path && info.ModTime().Equal(cache.modTime) && info.Size() == cache.size {
		return cache.enabled
	}
	var config struct {
		TUI struct {
			StatusLine []string `toml:"status_line"`
		} `toml:"tui"`
	}
	_, err = toml.DecodeFile(path, &config)
	items := config.TUI.StatusLine
	cache.path, cache.modTime, cache.size = path, info.ModTime(), info.Size()
	cache.enabled = err == nil && len(items) == 1 && (items[0] == "thread-id" || items[0] == "session-id")
	return cache.enabled
}

func displayedThread(ansi string) string {
	lines := screen.Parse(ansi)
	end := len(lines) - 1
	for end >= 0 && strings.TrimSpace(lines[end].Text()) == "" {
		end--
	}
	if end >= 0 {
		switch strings.TrimSpace(lines[end].Text()) {
		case "← for agents · ? for shortcuts", "? for shortcuts":
			end--
		}
	}
	if end < 2 {
		return ""
	}
	match := threadFooter.FindStringSubmatch(lines[end].Text())
	belowComposer := strings.TrimSpace(lines[end-1].Text())
	if match == nil || shaded(lines[end]) || strings.Trim(belowComposer, "─") != "" {
		return ""
	}
	// The configured footer is below the live composer, never an ID from
	// scrollback, the input draft, a title, or the resume picker.
	for i := end - 2; i >= 0; i-- {
		line := lines[i]
		if len(line.Spans) > 0 {
			first := line.Spans[0]
			if first.Bold && !first.Dim && strings.HasPrefix(first.Text, "›") {
				return match[1]
			}
		}
		if !shaded(line) {
			break
		}
	}
	return ""
}
