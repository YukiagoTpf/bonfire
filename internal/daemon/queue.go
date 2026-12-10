package daemon

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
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
	switch m.GetAction() {
	case pb.QueueActionKind_QUEUE_ACTION_KIND_SEND_NOW:
		qs, ok := ad.(agent.QueueSender)
		if !ok {
			return nil, protocol.Errorf(protocol.CodeUnsupported, "this agent's queue cannot be sent from the phone")
		}
		a.env.touch(sid)
		return &pb.QueueActionResult{}, queueError(qs.SendQueued(ctx, paneDriver{a.env.host, paneID}))
	case pb.QueueActionKind_QUEUE_ACTION_KIND_WITHDRAW:
		q, ok := ad.(agent.Queue)
		if !ok {
			return nil, protocol.Errorf(protocol.CodeUnsupported, "this agent's queued messages cannot be taken back from the phone")
		}
		a.env.touch(sid)
		text, err := a.withdraw(ctx, paneID, ad, q, sid, int(m.GetIndex()), m.GetText())
		if err != nil {
			return nil, err
		}
		return &pb.QueueActionResult{Text: text}, nil
	}
	return nil, protocol.Errorf(protocol.CodeInvalid, "unknown queue action")
}

// queueError turns what an agent said into what the phone is told.
func queueError(err error) error {
	var draft *agent.InputDraft
	switch {
	case err == nil:
		return nil
	case errors.Is(err, agent.ErrNothingQueued):
		return protocol.Errorf(protocol.CodeNotFound, "nothing is queued now")
	case errors.As(err, &draft):
		return draftRefusal(&screen.State{Draft: draft.Draft, DraftLines: draft.Lines})
	}
	return optionError(err)
}

// withdraw takes one message out of the queue. Agents only give the whole
// queue back, so: take it all into the prompt box, empty the box, and queue
// the others again in their order.
func (a *Actions) withdraw(ctx context.Context, paneID string, ad agent.Adapter, q agent.Queue, sid string, index int, text string) (string, error) {
	_, _, ident, _ := a.env.lookup(sid)
	r, err := a.env.host.Read(ctx, herdr.ReadRequest{PaneID: paneID, Source: herdr.SourceVisible, Format: herdr.FormatANSI})
	if err != nil {
		return "", err
	}
	src := agent.QueueSource{Screen: r.Text, Typed: a.submittedTexts(sid, "")}
	if ident != nil {
		src.Transcript = ident.Transcript
	}
	queued, err := q.Queued(src)
	if err != nil {
		return "", protocol.Errorf(protocol.CodeInvalid, "%v", err)
	}
	i := findQueued(queued, index, text)
	if i < 0 {
		return "", protocol.Errorf(protocol.CodeNotFound, "that message is not queued any more")
	}
	st := ad.ParseScreen(r.Text)
	if st.Draft != "" {
		return "", draftRefusal(st)
	}
	if !q.QueueReady(st, r.Text) {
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
		a.noteTyped(sid, t)
	}
	a.log.Info("queued message withdrawn", "session", sid, "kept", len(queued)-1)
	return queued[i], nil
}

// emptyBox empties the prompt box one key at a time, checking as it goes:
// in an empty box the same key does something else (Claude scrolls up).
func (a *Actions) emptyBox(ctx context.Context, paneID string, ad agent.Adapter, clear []string) error {
	return a.emptyBoxMatching(ctx, paneID, ad, clear, "")
}

// With an expected draft, stop if the box changed before clearing or
// shows anything other than the remaining prefix between key presses.
func (a *Actions) emptyBoxMatching(ctx context.Context, paneID string, ad agent.Adapter, clear []string, expected string) error {
	st, err := a.readScreen(ctx, paneID, ad)
	if err != nil {
		return err
	}
	if expected != "" && st.Draft != expected && st.Draft != "" {
		return errors.New("the draft changed before clearing")
	}
	for n := 4*st.DraftLines + 4; ; n-- {
		if st.Dialog != nil || !st.InputVisible {
			return errors.New("the prompt box is unavailable")
		}
		if st.Draft == "" {
			return nil
		}
		if n == 0 {
			return errors.New("the prompt box did not empty")
		}
		previous := st.Draft
		if err := a.env.host.SendKeys(ctx, paneID, clear); err != nil {
			return err
		}
		if st, err = a.readScreen(ctx, paneID, ad); err != nil {
			return err
		}
		if expected != "" && st.Dialog == nil && st.InputVisible && st.Draft == previous {
			// The key RPC can return before the terminal repaints. Give
			// the screen time to catch up before sending another clear.
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(150 * time.Millisecond):
			}
			if st, err = a.readScreen(ctx, paneID, ad); err != nil {
				return err
			}
		}
		if expected != "" && !strings.HasPrefix(previous, st.Draft) {
			return errors.New("the draft changed while clearing")
		}
	}
}

// findQueued finds a message the phone showed in the queue (the hub keeps
// the first 500 characters; the app keeps what it sent, maybe without a
// note on files), preferring the position it showed it at.
func findQueued(queued []string, index int, text string) int {
	text = clipRunes(text, maxQueuedText)
	same := func(j int) bool {
		return clipRunes(queued[j], maxQueuedText) == text || (text != "" && strings.HasPrefix(queued[j], text))
	}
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

// typedKeep is how long and how many of the messages typed into a pane are
// remembered: an agent that shows its queue cut short (Pi) is told them in
// full (agent.QueueSource.Typed).
const (
	typedKeep  = 30 * time.Minute
	typedLimit = 20
)

type typedText struct {
	*promptReceipt
	text, transcriptText string
}

// noteTyped remembers a message typed into a session's prompt box.
func (a *Actions) noteTyped(sid, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	if input := a.env.sessionInput(sid); input != nil {
		input.remember(&typedText{text: text, promptReceipt: &promptReceipt{start: promptPosition{at: time.Now()}, submitted: true}})
	}
}

// submittedTexts returns recent submissions, oldest first. A draft that
// also matches an unconfirmed write cannot safely be cleared as a restore.
func (a *Actions) submittedTexts(sid, draft string) []string {
	input := a.env.sessionInput(sid)
	if input == nil {
		return nil
	}
	input.mu.Lock()
	defer input.mu.Unlock()
	var out []string
	for _, t := range input.typed {
		if time.Since(t.start.at) >= typedKeep {
			continue
		}
		if !t.submitted && stillTyped(draft, t.text) {
			return nil
		}
		if t.submitted && t.text != "" {
			out = append(out, t.text)
		}
	}
	return out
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
