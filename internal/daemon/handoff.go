package daemon

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Going between the computer and other devices (docs/architecture.md §8.6).

// warpRecent is how many sessions `bonfire warp` lists.
const warpRecent = 9

// FocusSession brings a session's pane forward in herdr on this computer
// ("back to the computer").
func (a *Actions) FocusSession(ctx context.Context, m *pb.FocusSession) error {
	paneID, _, err := a.pane(ctx, m.GetSession().GetSessionId())
	if err != nil {
		return err
	}
	return a.env.host.PaneFocus(ctx, paneID)
}

// WarpRequest is `bonfire warp [session]` on the daemon socket
// (docs/protocol.md §12.3).
type WarpRequest struct {
	Kind   string `json:"kind"`
	Target string `json:"target,omitempty"`
}

// WarpSession is a running session as `bonfire warp` shows it.
type WarpSession struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Workspace string `json:"workspace,omitempty"`
	Pane      string `json:"pane"`
	// Last time a device acted on it from afar (Unix ms).
	RemoteAtMs int64 `json:"remote_at_ms,omitempty"`
}

// WarpResponse lists the sessions used from other devices lately, or says
// which one herdr shows now. With an error, Sessions are the candidates.
type WarpResponse struct {
	Sessions []WarpSession `json:"sessions,omitempty"`
	Focused  *WarpSession  `json:"focused,omitempty"`
	Error    string        `json:"error,omitempty"`
}

// Warp brings the session target names forward in herdr; without a target
// it lists the sessions used from other devices lately, last used first.
// target is a number from that list, a session or pane id, the start of
// the agent's session id, or words of the title or workspace.
func (a *Actions) Warp(ctx context.Context, target string) WarpResponse {
	all := a.env.warpSessions()
	var recent []WarpSession
	for _, s := range all {
		if s.RemoteAtMs > 0 && len(recent) < warpRecent {
			recent = append(recent, s)
		}
	}
	target = strings.TrimSpace(target)
	if target == "" {
		return WarpResponse{Sessions: recent}
	}
	var hits []WarpSession
	if n, err := strconv.Atoi(target); err == nil {
		if n < 1 || n > len(recent) {
			return WarpResponse{Error: "no session " + target + " in the list", Sessions: recent}
		}
		hits = recent[n-1 : n]
	} else {
		hits = matchSessions(all, target)
	}
	switch len(hits) {
	case 0:
		return WarpResponse{Error: "no running session matches " + strconv.Quote(target)}
	case 1:
	default:
		return WarpResponse{Error: "more than one session matches " + strconv.Quote(target), Sessions: hits}
	}
	pick := hits[0]
	if err := a.FocusSession(ctx, &pb.FocusSession{Session: &pb.SessionRef{SessionId: pick.ID}}); err != nil {
		return WarpResponse{Error: err.Error()}
	}
	return WarpResponse{Focused: &pick}
}

// matchSessions finds target by id first, then by words.
func matchSessions(all []WarpSession, target string) []WarpSession {
	var exact, words []WarpSession
	low := strings.ToLower(target)
	for _, s := range all {
		_, agentID, _ := strings.Cut(s.ID, ":")
		switch {
		case s.ID == target || s.Pane == target || strings.HasPrefix(agentID, target):
			exact = append(exact, s)
		case strings.Contains(strings.ToLower(s.Title), low) || strings.Contains(strings.ToLower(s.Workspace), low):
			words = append(words, s)
		}
	}
	if len(exact) > 0 {
		return exact
	}
	return words
}

// warpSessions lists the running sessions, those used from afar last
// first.
func (e *Env) warpSessions() []WarpSession {
	e.mu.Lock()
	var out []WarpSession
	for _, s := range e.sessions {
		if !s.live || s.paneID == "" {
			continue
		}
		d := s.proto()
		w := WarpSession{ID: s.id, Title: d.Title, Workspace: s.workspace, Pane: s.paneID}
		if !s.remoteAt.IsZero() {
			w.RemoteAtMs = s.remoteAt.UnixMilli()
		}
		out = append(out, w)
	}
	e.mu.Unlock()
	slices.SortFunc(out, func(a, b WarpSession) int {
		return cmp.Or(cmp.Compare(b.RemoteAtMs, a.RemoteAtMs), cmp.Compare(a.Title, b.Title), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// Warp asks the daemon at socketPath for `bonfire warp [target]`.
func Warp(socketPath, target string) (*WarpResponse, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	c, err := dialLocal(ctx, socketPath)
	cancel()
	if err != nil {
		return nil, errors.New("the bonfire daemon is not running")
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(15 * time.Second))
	if err := writeJSON(c, WarpRequest{Kind: "warp", Target: target}); err != nil {
		return nil, err
	}
	line, err := bufio.NewReader(c).ReadBytes('\n')
	if err != nil {
		return nil, err
	}
	var resp WarpResponse
	if err := json.Unmarshal(line, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}
