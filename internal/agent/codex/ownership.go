package codex

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"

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

// PaneIdentityConfigured requires the dedicated native ID because a plain
// UUID can also be a user-assigned thread title.
func (a *Adapter) PaneIdentityConfigured() bool {
	if a.Home == "" {
		return false
	}
	var config struct {
		TUI struct {
			StatusLine []string `toml:"status_line"`
		} `toml:"tui"`
	}
	if _, err := toml.DecodeFile(filepath.Join(a.Home, "config.toml"), &config); err != nil {
		return false
	}
	items := config.TUI.StatusLine
	return len(items) == 1 && (items[0] == "thread-id" || items[0] == "session-id")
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
	if match == nil || shaded(lines[end]) || strings.TrimSpace(lines[end-1].Text()) != "" {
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
