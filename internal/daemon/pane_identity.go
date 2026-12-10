package daemon

import (
	"context"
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
	read, err := e.host.Read(ctx, herdr.ReadRequest{PaneID: pane.PaneID, Source: herdr.SourceVisible, Format: herdr.FormatANSI})
	if err != nil || read == nil || read.PaneID != pane.PaneID || read.Truncated {
		return nil, ""
	}
	if id := v.IdentifyVisible(pane, info, read.Text); id != nil {
		return id, ""
	}
	if pane.Scroll == nil || pane.Scroll.OffsetFromBottom == 0 {
		if dialog := ad.ParseScreen(read.Text).Dialog; dialog != nil && dialog.Approval != nil {
			return nil, dialog.Rev
		}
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

// codexCompetes catches a duplicate that appeared after the last snapshot.
// Independent ids in the same directory can operate concurrently.
func (e *Env) codexCompetes(ctx context.Context, ad agent.Adapter, paneID, nativeID string) bool {
	snap, err := e.host.Snapshot(ctx)
	if err != nil {
		return true
	}
	for _, p := range snap.Panes {
		if p.PaneID == paneID || p.Agent != "codex" {
			continue
		}
		info, err := e.host.ProcessInfo(ctx, p.PaneID)
		if err != nil {
			return true
		}
		id, err := ad.Identify(&p, info)
		if err != nil || id.SessionID == nativeID {
			return true
		}
	}
	return false
}
