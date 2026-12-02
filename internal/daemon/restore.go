package daemon

import (
	"context"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/screen"
)

const interruptRestoreWait = 2 * time.Second

func (a *Actions) restoredPrompt(ad agent.Adapter, sid, draft string) (string, bool) {
	if restorer, ok := ad.(agent.PromptRestorer); ok {
		return restorer.RestoredPrompt(draft, a.typed(sid))
	}
	return "", false
}

func (a *Actions) clearRestoredPrompt(ctx context.Context, paneID string, ad agent.Adapter, draft string) error {
	return a.emptyBoxMatching(ctx, paneID, ad, []string{"ctrl+e", "ctrl+u"}, draft)
}

// restoreInterruptedPrompt watches for a message the agent put back into
// its prompt box after an interrupt and hands it to the hub as the
// session's draft; once the hub has it, the terminal box is emptied
// (docs/protocol.md §8.2). It waits without the typing lock, so a message
// sent right after the interrupt is not held up, and checks again under it.
func (a *Actions) restoreInterruptedPrompt(sid, paneID string, ad agent.Adapter, restorer agent.PromptRestorer) {
	if len(a.typed(sid)) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	watch, stop := context.WithTimeout(ctx, interruptRestoreWait)
	st, err := a.waitScreenFor(watch, paneID, ad, interruptRestoreWait, func(st *screen.State) bool {
		return st.Dialog != nil || st.InputVisible && st.Draft != ""
	})
	stop()
	if err != nil || st.Dialog != nil {
		return
	}
	defer a.lockTyping(sid)()
	if currentPane, _, err := a.pane(ctx, sid); err != nil || currentPane != paneID {
		return
	}
	// A send may have gone in meanwhile: read again under the lock.
	if st, err = a.readScreen(ctx, paneID, ad); err != nil || st.Dialog != nil || !st.InputVisible || st.Draft == "" {
		return
	}
	text, ok := restorer.RestoredPrompt(st.Draft, a.typed(sid))
	if !ok {
		return
	}
	taken, err := a.requestDraftRestore(ctx, sid, text)
	if err != nil || !taken {
		a.log.Info("restored prompt left in the terminal", "session", sid, "err", err)
		return
	}
	// Local input and the pane itself can change while the hub replies.
	if currentPane, _, err := a.pane(ctx, sid); err != nil || currentPane != paneID {
		return
	}
	if err := a.clearRestoredPrompt(ctx, paneID, ad, st.Draft); err != nil {
		a.log.Warn("could not clear the restored prompt", "session", sid, "err", err)
	}
}

func (a *Actions) requestDraftRestore(ctx context.Context, sid, text string) (bool, error) {
	caller := a.env.hubCaller()
	if caller == nil {
		return false, protocol.Errorf(protocol.CodeDisconnected, "not connected to the hub")
	}
	ctx, cancel := context.WithTimeout(ctx, interruptRestoreWait)
	defer cancel()
	reply, err := caller.Call(ctx, &pb.Envelope{Body: &pb.Envelope_RestoreDraft{RestoreDraft: &pb.RestoreDraft{
		EnvId: a.env.ID, SessionId: sid, Text: text,
	}}})
	if err != nil {
		return false, err
	}
	result := reply.GetRestoreDraftResult()
	if result == nil {
		return false, protocol.Errorf(protocol.CodeInternal, "unexpected draft restore reply")
	}
	return result.GetTaken(), nil
}
