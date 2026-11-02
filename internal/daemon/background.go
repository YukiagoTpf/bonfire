package daemon

import (
	"context"
	"errors"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// StopBackgroundTask stops something the agent runs in the background
// (docs/protocol.md §6.7), the way one does at the keyboard: Claude's
// /tasks, Codex's /stop. The agent may be at work.
func (a *Actions) StopBackgroundTask(ctx context.Context, m *pb.StopBackgroundTask) error {
	sid := m.GetSession().GetSessionId()
	_, ad, ident, _ := a.env.lookup(sid)
	if ad == nil {
		return protocol.Errorf(protocol.CodeNotFound, "no session %s", sid)
	}
	one, canOne := ad.(agent.BackgroundStopper)
	all, canAll := ad.(agent.BackgroundStopperAll)
	switch {
	case m.GetAll() && !canAll:
		return protocol.Errorf(protocol.CodeUnsupported, "this agent cannot stop all its background tasks from the phone")
	case !m.GetAll() && !canOne:
		return protocol.Errorf(protocol.CodeUnsupported, "this agent cannot stop one background task from the phone")
	case !m.GetAll() && m.GetToolUseId() == "":
		return protocol.Errorf(protocol.CodeInvalid, "which task?")
	}
	paneID, done, err := a.typable(ctx, sid)
	if err != nil {
		return err
	}
	defer done()
	d := paneDriver{a.env.host, paneID}
	if m.GetAll() {
		err = all.StopAllBackground(ctx, d)
	} else {
		transcript := ""
		if ident != nil {
			transcript = ident.Transcript
		}
		err = one.StopBackground(ctx, d, transcript, m.GetToolUseId())
	}
	if errors.Is(err, agent.ErrNoSuchTask) {
		return protocol.Errorf(protocol.CodeNotFound, "that task does not run any more")
	}
	if err != nil {
		return optionError(err)
	}
	a.log.Info("background task stopped", "session", sid, "task", m.GetToolUseId(), "all", m.GetAll())
	return nil
}

// typable checks that a command can be typed into the agent's prompt box:
// no dialog, nothing typed on the computer. Unlike ready, the agent may be
// at work. It holds the session's typing lock until done is called.
func (a *Actions) typable(ctx context.Context, sid string) (paneID string, done func(), err error) {
	if a.cfg.Policy.DisableSend {
		return "", nil, protocol.Errorf(protocol.CodeForbidden, "sending is disabled on this machine")
	}
	paneID, ad, err := a.pane(ctx, sid)
	if err != nil {
		return "", nil, err
	}
	done = a.lockTyping(sid)
	st, err := a.readScreen(ctx, paneID, ad)
	switch {
	case err != nil:
		done()
		return "", nil, refused(pb.Refusal_REFUSAL_PANE_CHANGED, "cannot read the screen")
	case st.Dialog != nil || !st.InputVisible:
		done()
		return "", nil, refused(pb.Refusal_REFUSAL_DIALOG_OPEN, "a dialog is waiting for an answer")
	case st.Draft != "":
		done()
		return "", nil, draftRefusal(st)
	}
	a.env.touch(sid)
	return paneID, done, nil
}
