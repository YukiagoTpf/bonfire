package daemon

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// How long EndSession waits for the agent to exit before closing its pane.
const (
	endExitWait = 8 * time.Second
	endExitPoll = 300 * time.Millisecond
)

// Session options and compaction (docs/features.md §3.9, §3.10): typed into
// the agent like a message, so the same checks come first, and only while
// the agent waits.

// SetSessionOptions changes a session's thinking effort, model or
// permission mode, for that session only.
func (a *Actions) SetSessionOptions(ctx context.Context, m *pb.SetSessionOptions) error {
	sid := m.GetSession().GetSessionId()
	_, ad, _, _ := a.env.lookup(sid)
	opts, _ := ad.(agent.Options)
	perms, _ := ad.(agent.Permissions)
	if ad != nil && ((m.GetEffort() != "" || m.GetModel() != "") && opts == nil || m.GetPermissionMode() != "" && perms == nil) {
		return protocol.Errorf(protocol.CodeUnsupported, "this agent's settings cannot be changed from here yet")
	}
	paneID, done, err := a.ready(ctx, sid)
	if err != nil {
		return err
	}
	defer done()
	d := paneDriver{a.env.host, paneID}
	// What the screen said goes out before the transcript says it.
	if model := m.GetModel(); model != "" {
		seen, err := opts.SetModel(ctx, d, model)
		if seen != nil {
			a.env.noteMeta(sid, seen)
		}
		if err != nil {
			return optionError(err)
		}
	}
	if e := m.GetEffort(); e != "" {
		if by := a.effortPinnedBy(sid, ad); by != "" {
			return refused(pb.Refusal_REFUSAL_PINNED, "the effort is fixed on the computer by "+by+"; /effort would change nothing")
		}
		seen, err := opts.SetEffort(ctx, d, e)
		if seen != nil {
			a.env.noteMeta(sid, seen)
		}
		if err != nil {
			return optionError(err)
		}
	}
	if mode := m.GetPermissionMode(); mode != "" {
		if err := perms.SetPermissionMode(ctx, d, mode); err != nil {
			return optionError(err)
		}
		// The transcript says so only with the next prompt.
		a.env.noteMeta(sid, &pb.SessionMeta{PermissionMode: mode})
	}
	return nil
}

// effortPinnedBy names what fixes a session's effort on the computer, so
// that /effort would only pretend (ui-research.md R18); "" when nothing.
func (a *Actions) effortPinnedBy(sid string, ad agent.Adapter) string {
	p, ok := ad.(agent.PinnedEffort)
	if !ok {
		return ""
	}
	_, _, ident, _ := a.env.lookup(sid)
	return p.EffortPinnedBy(ident)
}

// ListModels reads the models the agent offers the session.
func (a *Actions) ListModels(ctx context.Context, m *pb.ListModels) (*pb.ModelList, error) {
	if m.GetSession().GetSessionId() == "" {
		return a.newSessionModels(ctx, m.GetLauncher())
	}
	opts, d, done, err := a.options(ctx, m.GetSession().GetSessionId())
	if err != nil {
		return nil, err
	}
	defer done()
	models, err := opts.Models(ctx, d)
	if err != nil {
		return nil, optionError(err)
	}
	return &pb.ModelList{Models: models}, nil
}

// newSessionModels lists what a new session with a launcher may start
// with (the welcome page, docs/features.md §3.11).
func (a *Actions) newSessionModels(ctx context.Context, launcher string) (*pb.ModelList, error) {
	l, ok := a.cfg.Launcher(launcher)
	if !ok {
		return nil, protocol.Errorf(protocol.CodeInvalid, "no launcher %q on this machine", launcher)
	}
	nm, ok := a.adapters[l.Agent].(agent.NewSessionModels)
	if !ok {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "agent %q lists no models", l.Agent)
	}
	models, err := nm.NewSessionModels(ctx)
	if err != nil {
		return nil, err
	}
	return &pb.ModelList{Models: models}, nil
}

// Compact asks the agent to compact its context: /compact, the same for
// every agent.
func (a *Actions) Compact(ctx context.Context, m *pb.Compact) error {
	sid := m.GetSession().GetSessionId()
	paneID, done, err := a.ready(ctx, sid)
	if err != nil {
		return err
	}
	defer done()
	cmd := strings.TrimSpace("/compact " + strings.Join(strings.Fields(m.GetInstructions()), " "))
	_, err = a.env.host.AgentPrompt(ctx, paneID, cmd)
	return err
}

// EndSession makes the agent exit on its own (so it writes its transcript),
// and with close_pane closes the agent's pane once it is gone. The session
// then reports not_running and can be resumed with StartSession.
func (a *Actions) EndSession(ctx context.Context, m *pb.EndSession) error {
	sid := m.GetSession().GetSessionId()
	_, ad, _, _ := a.env.lookup(sid)
	if ad == nil {
		return protocol.Errorf(protocol.CodeNotFound, "no such session")
	}
	paneID, done, err := a.ready(ctx, sid)
	if err != nil {
		if m.GetForce() && protocol.CodeOf(err) == protocol.CodeRefused {
			return a.closeAgentPane(ctx, sid)
		}
		return err
	}
	defer done()
	if _, err := a.env.host.AgentPrompt(ctx, paneID, ad.ExitCommand()); err != nil {
		return err
	}
	if m.GetClosePane() && a.awaitAgentGone(ctx, paneID) {
		return a.env.host.PaneClose(ctx, paneID)
	}
	return nil
}

// closeAgentPane closes the pane of a session that cannot be asked to exit
// (at work, asking, a draft): a team member being ended (EndSession.force).
func (a *Actions) closeAgentPane(ctx context.Context, sid string) error {
	defer a.lockTyping(sid)()
	paneID, _, err := a.pane(ctx, sid)
	if err != nil {
		return err
	}
	a.log.Info("closing the pane of a busy session", "session", sid, "pane", paneID)
	return a.env.host.PaneClose(ctx, paneID)
}

// awaitAgentGone waits for the agent to leave the pane, so its exit finishes
// before the pane is closed. It returns whether the pane is still there to
// close: false once the pane itself is gone, true if the agent left (or the
// wait lapsed, in which case the caller closes anyway).
func (a *Actions) awaitAgentGone(ctx context.Context, paneID string) bool {
	ctx, cancel := context.WithTimeout(ctx, endExitWait)
	defer cancel()
	for {
		if snap, err := a.env.host.Snapshot(ctx); err == nil {
			here, running := paneAgent(snap, paneID)
			if !here {
				return false
			}
			if running == "" {
				return true
			}
		}
		select {
		case <-ctx.Done():
			return true
		case <-time.After(endExitPoll):
		}
	}
}

// paneAgent reports whether the pane is in the snapshot and which agent, if
// any, it runs.
func paneAgent(snap *herdr.Snapshot, paneID string) (here bool, agent string) {
	for _, p := range snap.Panes {
		if p.PaneID == paneID {
			return true, p.Agent
		}
	}
	return false, ""
}

// options gets a session ready for its agent's pickers.
func (a *Actions) options(ctx context.Context, sid string) (agent.Options, agent.Driver, func(), error) {
	_, ad, _, _ := a.env.lookup(sid)
	opts, ok := ad.(agent.Options)
	if !ok {
		return nil, nil, nil, protocol.Errorf(protocol.CodeUnsupported, "this agent's model and effort cannot be changed from here yet")
	}
	paneID, done, err := a.ready(ctx, sid)
	if err != nil {
		return nil, nil, nil, err
	}
	return opts, paneDriver{a.env.host, paneID}, done, nil
}

// ready checks that the agent waits with an empty prompt box, and holds the
// session's typing lock until done is called.
func (a *Actions) ready(ctx context.Context, sid string) (paneID string, done func(), err error) {
	if a.cfg.Policy.DisableSend {
		return "", nil, protocol.Errorf(protocol.CodeForbidden, "sending is disabled on this machine")
	}
	paneID, ad, err := a.pane(ctx, sid)
	if err != nil {
		return "", nil, err
	}
	done = a.lockTyping(sid)
	fail := func(e error) (string, func(), error) {
		done()
		return "", nil, e
	}
	switch a.env.statusOfSession(sid) {
	case herdr.StatusWorking:
		return fail(refused(pb.Refusal_REFUSAL_BUSY, "the agent is at work"))
	case herdr.StatusBlocked:
		return fail(refused(pb.Refusal_REFUSAL_DIALOG_OPEN, "a dialog is waiting for an answer"))
	}
	st, err := a.readScreen(ctx, paneID, ad)
	switch {
	case err != nil:
		return fail(refused(pb.Refusal_REFUSAL_PANE_CHANGED, "cannot read the screen"))
	case st.Dialog != nil || !st.InputVisible:
		return fail(refused(pb.Refusal_REFUSAL_DIALOG_OPEN, "a dialog is waiting for an answer"))
	case st.Draft != "":
		return fail(draftRefusal(st))
	}
	a.env.touch(sid)
	return paneID, done, nil
}

// lockTyping holds a session's typing lock; call the result to let go.
func (a *Actions) lockTyping(sid string) func() {
	if input := a.env.sessionInput(sid); input != nil {
		sid = input.lockID
	}
	a.mu.Lock()
	l := a.typing[sid]
	if l == nil {
		l = &sync.Mutex{}
		a.typing[sid] = l
	}
	a.mu.Unlock()
	l.Lock()
	return l.Unlock
}

func optionError(err error) error {
	switch {
	case errors.Is(err, agent.ErrNotConfirmed):
		return refused(pb.Refusal_REFUSAL_NOT_CONFIRMED, err.Error())
	case errors.Is(err, agent.ErrNoSuchOption):
		return protocol.Errorf(protocol.CodeInvalid, "%v", err)
	}
	return err
}

// paneDriver works a pane for an agent's pickers.
type paneDriver struct {
	host   Host
	paneID string
}

func (d paneDriver) Command(ctx context.Context, text string) error {
	_, err := d.host.AgentPrompt(ctx, d.paneID, text)
	return err
}

func (d paneDriver) Keys(ctx context.Context, keys ...string) error {
	return d.host.SendKeys(ctx, d.paneID, keys)
}

// Type pastes words without pressing Enter.
func (d paneDriver) Type(ctx context.Context, text string) error {
	return d.host.SendInput(ctx, d.paneID, text, nil)
}

func (d paneDriver) Screen(ctx context.Context) (string, error) {
	r, err := d.host.Read(ctx, herdr.ReadRequest{PaneID: d.paneID, Source: herdr.SourceVisible, Format: herdr.FormatANSI})
	if err != nil {
		return "", err
	}
	return r.Text, nil
}
