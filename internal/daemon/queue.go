package daemon

import (
	"context"
	"errors"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/screen"
)

// Working an agent's input queue from the phone (docs/protocol.md §6.5).

// maxQueuedText is how much of a queued message the hub keeps.
const maxQueuedText = 500

// QueueAction hands the queued messages to the agent now, or takes one
// back out of the queue.
func (a *Actions) QueueAction(ctx context.Context, m *pb.QueueAction) (*pb.QueueActionResult, error) {
	sid := m.GetSession().GetSessionId()
	defer a.lockTyping(sid)()
	if a.cfg.Policy.DisableSend {
		return nil, protocol.Errorf(protocol.CodeForbidden, "sending is disabled on this machine")
	}
	paneID, ad, err := a.pane(ctx, sid)
	if err != nil {
		return nil, err
	}
	q, ok := ad.(agent.Queue)
	if !ok {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "this agent's queue cannot be worked from the phone")
	}
	a.env.touch(sid)
	switch m.GetAction() {
	case pb.QueueActionKind_QUEUE_ACTION_KIND_SEND_NOW:
		return &pb.QueueActionResult{}, a.env.host.SendKeys(ctx, paneID, q.SendNowKeys())
	case pb.QueueActionKind_QUEUE_ACTION_KIND_WITHDRAW:
		text, err := a.withdraw(ctx, paneID, ad, q, sid, int(m.GetIndex()), m.GetText())
		if err != nil {
			return nil, err
		}
		return &pb.QueueActionResult{Text: text}, nil
	}
	return nil, protocol.Errorf(protocol.CodeInvalid, "unknown queue action")
}

// withdraw takes one message out of the queue. Agents only give the whole
// queue back, so: take it all into the prompt box, empty the box, and queue
// the others again in their order.
func (a *Actions) withdraw(ctx context.Context, paneID string, ad agent.Adapter, q agent.Queue, sid string, index int, text string) (string, error) {
	_, _, ident, _ := a.env.lookup(sid)
	if ident == nil || ident.Transcript == "" {
		return "", protocol.Errorf(protocol.CodeNotFound, "no transcript to read the queue from")
	}
	queued, err := q.Queued(ident.Transcript)
	if err != nil {
		return "", err
	}
	i := findQueued(queued, index, text)
	if i < 0 {
		return "", protocol.Errorf(protocol.CodeNotFound, "that message is not queued any more")
	}
	st, err := a.readScreen(ctx, paneID, ad)
	if err != nil {
		return "", err
	}
	if st.Draft != "" {
		return "", draftRefusal(st)
	}
	if !q.QueueReady(st) {
		// Up in an empty box with nothing queued brings back the last
		// prompt; better not.
		return "", protocol.Errorf(protocol.CodeNotFound, "nothing is queued now")
	}
	if err := a.env.host.SendKeys(ctx, paneID, q.PullQueueKeys()); err != nil {
		return "", err
	}
	if _, err := a.waitScreen(ctx, paneID, ad, func(st *screen.State) bool { return st.Draft != "" }); err != nil {
		return "", protocol.Errorf(protocol.CodeInternal, "the queued messages did not come back into the prompt box")
	}
	if err := a.emptyBox(ctx, paneID, ad, q.ClearLineKeys()); err != nil {
		return "", protocol.Errorf(protocol.CodeInternal, "the prompt box did not empty; the queued messages are in it on the computer")
	}
	for j, t := range queued {
		if j == i {
			continue
		}
		if _, err := a.env.host.AgentPrompt(ctx, paneID, t); err != nil {
			return "", err
		}
	}
	a.log.Info("queued message withdrawn", "session", sid, "kept", len(queued)-1)
	return queued[i], nil
}

// emptyBox empties the prompt box one key at a time, checking as it goes:
// in an empty box the same key does something else (Claude scrolls up).
func (a *Actions) emptyBox(ctx context.Context, paneID string, ad agent.Adapter, clear []string) error {
	st, err := a.readScreen(ctx, paneID, ad)
	if err != nil {
		return err
	}
	for n := 4*st.DraftLines + 4; st.Draft != "" && n > 0; n-- {
		if err := a.env.host.SendKeys(ctx, paneID, clear); err != nil {
			return err
		}
		if st, err = a.readScreen(ctx, paneID, ad); err != nil {
			return err
		}
	}
	if st.Draft != "" {
		return errors.New("the prompt box did not empty")
	}
	return nil
}

// findQueued finds a message the hub showed (clipped) in the queue,
// preferring the position it showed it at.
func findQueued(queued []string, index int, text string) int {
	same := func(j int) bool { return clipRunes(queued[j], maxQueuedText) == text }
	if index >= 0 && index < len(queued) && same(index) {
		return index
	}
	for j := range queued {
		if same(j) {
			return j
		}
	}
	return -1
}

// waitScreen reads the screen until ok holds, for up to two seconds.
func (a *Actions) waitScreen(ctx context.Context, paneID string, ad agent.Adapter, ok func(*screen.State) bool) (*screen.State, error) {
	return a.waitScreenFor(ctx, paneID, ad, 2*time.Second, ok)
}

func (a *Actions) waitScreenFor(ctx context.Context, paneID string, ad agent.Adapter, d time.Duration, ok func(*screen.State) bool) (*screen.State, error) {
	end := time.Now().Add(d)
	for {
		st, err := a.readScreen(ctx, paneID, ad)
		if err != nil {
			return nil, err
		}
		if ok(st) {
			return st, nil
		}
		if time.Now().After(end) {
			return nil, context.DeadlineExceeded
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func clipRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
