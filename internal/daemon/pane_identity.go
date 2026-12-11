package daemon

import (
	"context"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/codex"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
)

func (e *Env) unverifiedPane(sessionID string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.paneUnverifiedLocked(sessionID)
}

func (e *Env) paneUnverifiedLocked(sessionID string) bool {
	return e.unboundCodexLocked(sessionID) || e.footerUnverified[sessionID]
}

func (e *Env) unboundCodexLocked(sessionID string) bool {
	return e.defaultCodex && strings.HasPrefix(sessionID, "codex:") && e.ambiguous[sessionID] && !e.footerUnverified[sessionID]
}

func (e *Env) unverifiedFooter(sessionID string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.footerUnverified[sessionID]
}

type visibleIdentifier interface {
	PaneIdentityConfigured() bool
	IdentifyVisible(*herdr.Pane, *herdr.ProcessInfo, string) *agent.Identity
}

func codexFooterConfigured(ad agent.Adapter) bool {
	v, ok := ad.(visibleIdentifier)
	return ok && v.PaneIdentityConfigured()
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

// verifiedCodexPane reads the live footer or confirms an approval
// still covering a recently seen footer in the same foreground process.
func (e *Env) verifiedCodexPane(ctx context.Context, ad agent.Adapter, pane *herdr.Pane, info *herdr.ProcessInfo, approvalRev string, terminal bool) (*agent.Identity, string) {
	id, rev := e.visibleIdentity(ctx, ad, pane, info)
	if id == nil && rev != "" && (terminal || rev == approvalRev) {
		if held := e.approvalIdentity(pane, codex.CodexPID(info), rev); held != nil {
			return held, rev
		}
	}
	return id, ""
}

// duplicateFooter catches an additional verified claimant since the last
// reconciliation. Shared-service and startup hints cannot displace a footer.
func (e *Env) duplicateFooter(ctx context.Context, ad agent.Adapter, target *herdr.Pane, nativeID string) bool {
	snap, err := e.host.Snapshot(ctx)
	if err != nil {
		return true
	}
	present := false
	for _, p := range snap.Panes {
		if p.PaneID == target.PaneID {
			if p.Agent != "codex" || p.TerminalID != target.TerminalID {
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
		peer, _ := e.verifiedCodexPane(ctx, ad, &p, info, "", true)
		if peer != nil && peer.SessionID == nativeID {
			return true
		}
	}
	return !present
}
