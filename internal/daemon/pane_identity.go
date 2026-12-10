package daemon

import (
	"context"
	"path/filepath"
	"runtime"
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

// The first observation of a hidden footer must follow a verified read
// within two snapshots. Subsequent reads must show the same approval.
const approvalPaneGrace = 2 * snapshotEvery

func (e *Env) visibleIdentity(ctx context.Context, ad agent.Adapter, pane *herdr.Pane, info *herdr.ProcessInfo) (*agent.Identity, string) {
	v, ok := ad.(visibleIdentifier)
	if !ok || !v.PaneIdentityConfigured() {
		return nil, ""
	}
	req := herdr.ReadRequest{PaneID: pane.PaneID, Source: herdr.SourceVisible, Format: herdr.FormatANSI}
	live := *pane
	if pane.Scroll != nil && pane.Scroll.OffsetFromBottom != 0 {
		// herdr's recent ANSI read ends at the live grid, regardless of
		// scroll offset. Limit it to one screen so scrollback cannot supply
		// the composer/footer. Truncated here just means older rows exist.
		if pane.Scroll.ViewportRows <= 0 || pane.Scroll.ViewportRows > 1000 {
			return nil, ""
		}
		req.Source, req.Lines = herdr.SourceRecent, pane.Scroll.ViewportRows
		live.Scroll = nil
	}
	read, err := e.host.Read(ctx, req)
	if err != nil || read == nil || read.PaneID != pane.PaneID || req.Source == herdr.SourceVisible && read.Truncated {
		return nil, ""
	}
	if id := v.IdentifyVisible(&live, info, read.Text); id != nil {
		return id, ""
	}
	if dialog := ad.ParseScreen(read.Text).Dialog; dialog != nil && dialog.Approval != nil {
		return nil, dialog.Rev
	}
	return nil, ""
}

// approvalIdentity carries forward a verified identity while a specific
// approval covers the footer, without treating it as a new proof.
func (e *Env) approvalIdentity(pane *herdr.Pane, pid int, rev string) *agent.Identity {
	if pid <= 1 || rev == "" {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.byPane[pane.PaneID]
	if s == nil || !s.live || s.ident == nil || !s.ident.PaneVerified || s.ident.PID != pid ||
		s.pane.TerminalID != pane.TerminalID || s.pane.AgentSession != nil && pane.AgentSession != nil &&
		*s.pane.AgentSession != *pane.AgentSession {
		return nil
	}
	if s.approvalRev == rev || s.approvalRev == "" && e.now().Sub(s.lastPaneProof) <= approvalPaneGrace {
		return s.ident
	}
	return nil
}

// codexPaneProven distinguishes direct launch evidence from a guessed ID.
// With the dedicated footer configured, only a current footer or a
// recognized approval carried from it can verify the displayed thread.
func codexPaneProven(id *agent.Identity) bool {
	return id.PaneVerified || id.PaneStartupProof && !id.RequirePaneProof
}

func codexFolder(pane *herdr.Pane) string {
	dir := pane.ForegroundCwd
	if dir == "" {
		dir = pane.Cwd
	}
	if dir == "" {
		return ""
	}
	dir = filepath.Clean(dir)
	if runtime.GOOS == "windows" {
		dir = strings.ToLower(dir)
	}
	return dir
}

func codexFolderCounts(panes []herdr.Pane) map[string]int {
	count := make(map[string]int)
	for _, p := range panes {
		if p.Agent == "codex" {
			count[codexFolder(&p)]++
		}
	}
	return count
}

func sharedCodexFolder(folders map[string]int, pane *herdr.Pane) bool {
	folder := codexFolder(pane)
	if folder == "" {
		return len(folders) > 1 || folders[""] > 1
	}
	return folders[folder]+folders[""] > 1
}

type codexPaneLaunch struct {
	SessionID  string `json:"codex_session_id"`
	TerminalID string `json:"terminal_id,omitempty"`
	PID        int    `json:"pid,omitempty"`
}

// observeCodex gives a verified footer precedence over startup evidence.
// A persisted record is tagged as Codex, then pinned to its first observed
// foreground process and terminal. A replacement must bring its own proof.
func (e *Env) observeCodex(ctx context.Context, ad agent.Adapter, p *herdr.Pane, info *herdr.ProcessInfo) (*agent.Identity, string, error) {
	id, approval := e.visibleIdentity(ctx, ad, p, info)
	if id == nil {
		var err error
		id, err = ad.Identify(p, info)
		if err != nil {
			return nil, "", err
		}
	}
	if id.PID <= 1 {
		return id, approval, nil
	}
	e.mu.Lock()
	launch, ok := e.codexLaunches[p.PaneID]
	if ok {
		switch {
		case launch.PID != 0 && (launch.PID != id.PID || launch.TerminalID != p.TerminalID),
			(id.PaneVerified || id.PaneStartupProof) && id.SessionID != launch.SessionID:
			delete(e.codexLaunches, p.PaneID)
			e.saveLaunchesLocked()
			ok = false
		case launch.PID == 0:
			launch.PID, launch.TerminalID = id.PID, p.TerminalID
			e.codexLaunches[p.PaneID] = launch
			e.saveLaunchesLocked()
		}
	}
	e.mu.Unlock()
	if ok && !id.PaneVerified && !id.PaneStartupProof {
		if adapter, ok := ad.(interface{ LaunchTranscript(string) string }); ok {
			id.SessionID, id.Transcript = launch.SessionID, adapter.LaunchTranscript(launch.SessionID)
			id.Provisional, id.PaneStartupProof = false, true
		}
	}
	return id, approval, nil
}

// codexCompetes repeats the snapshot-side ownership decision before a
// write, including panes opened since the last reconciliation.
func (e *Env) codexCompetes(ctx context.Context, ad agent.Adapter, target *herdr.Pane, id *agent.Identity) bool {
	snap, err := e.host.Snapshot(ctx)
	if err != nil {
		return true
	}
	folders := codexFolderCounts(snap.Panes)
	proven := codexPaneProven(id)
	if !proven && !id.Provisional && sharedCodexFolder(folders, target) {
		return true
	}
	present := false
	for _, p := range snap.Panes {
		if p.PaneID == target.PaneID {
			if p.Agent != "codex" || p.TerminalID != target.TerminalID || codexFolder(&p) != codexFolder(target) {
				return true
			}
			present = true
			continue
		}
		if p.Agent != "codex" {
			continue
		}
		info, err := e.host.ProcessInfo(ctx, p.PaneID)
		if err != nil {
			return true
		}
		peer, rev, err := e.observeCodex(ctx, ad, &p, info)
		if err != nil {
			return true
		}
		if held := e.approvalIdentity(&p, peer.PID, rev); held != nil {
			peer = held
		}
		if peer.SessionID == id.SessionID && (!proven || codexPaneProven(peer)) {
			return true
		}
	}
	return !present
}
