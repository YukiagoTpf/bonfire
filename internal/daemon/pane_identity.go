package daemon

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
)

func (e *Env) unverifiedCodexPane(sessionID string) bool {
	return strings.HasPrefix(sessionID, "codex:") && e.ambiguousSession(sessionID)
}

type visibleIdentifier interface {
	PaneIdentityConfigured() bool
	IdentifyVisible(*herdr.Pane, *herdr.ProcessInfo, string) *agent.Identity
}

func (e *Env) visibleIdentity(ctx context.Context, ad agent.Adapter, pane *herdr.Pane, info *herdr.ProcessInfo) *agent.Identity {
	v, ok := ad.(visibleIdentifier)
	if !ok || !v.PaneIdentityConfigured() {
		return nil
	}
	read, err := e.host.Read(ctx, herdr.ReadRequest{PaneID: pane.PaneID, Source: herdr.SourceVisible, Format: herdr.FormatANSI})
	if err != nil || read == nil || read.PaneID != pane.PaneID || read.Truncated {
		return nil
	}
	return v.IdentifyVisible(pane, info, read.Text)
}

func paneDirectory(p *herdr.Pane) string {
	dir := p.ForegroundCwd
	if dir == "" {
		dir = p.Cwd
	}
	if dir == "" {
		return ""
	}
	return filepath.Clean(dir)
}

func codexDirectories(panes []herdr.Pane) map[string]int {
	counts := make(map[string]int)
	for _, p := range panes {
		if p.Agent == "codex" {
			counts[paneDirectory(&p)]++
		}
	}
	return counts
}
