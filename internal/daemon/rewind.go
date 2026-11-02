package daemon

import (
	"context"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/screen"
)

// maxRewindKeys bounds the walk up the agent's list of messages.
const maxRewindKeys = 300

// Rewind goes back to before one of the user's messages
// (docs/protocol.md §6.6): the agent's list of messages, up to the one
// asked for, then the option that restores the conversation, and the code
// too if asked. The agent puts the message back in its prompt box; that is
// emptied, as the phone puts it in its own.
func (a *Actions) Rewind(ctx context.Context, m *pb.Rewind) (*pb.Rewound, error) {
	sid := m.GetSession().GetSessionId()
	_, ad, _, _ := a.env.lookup(sid)
	if ad == nil {
		return nil, protocol.Errorf(protocol.CodeNotFound, "no such session")
	}
	rw, ok := ad.(agent.Rewinder)
	if !ok {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "this agent cannot go back from the phone")
	}
	paneID, done, err := a.ready(ctx, sid)
	if err != nil {
		return nil, err
	}
	defer done()
	plain := func() (string, error) {
		r, err := a.env.host.Read(ctx, herdr.ReadRequest{PaneID: paneID, Source: herdr.SourceVisible, Format: herdr.FormatText})
		if err != nil {
			return "", err
		}
		return r.Text, nil
	}
	listed := func(t string) bool { _, ok := rw.RewindSelected(t); return ok }
	if _, err := a.env.host.AgentPrompt(ctx, paneID, rw.RewindCommand()); err != nil {
		return nil, err
	}
	text, err := waitText(plain, listed)
	if err != nil {
		return nil, protocol.Errorf(protocol.CodeInternal, "the list of messages did not open")
	}
	// Up the list, newest first, to the message (the skip-th match).
	found, seen := false, uint32(0)
	for range maxRewindKeys {
		if err := a.env.host.SendKeys(ctx, paneID, []string{"up"}); err != nil {
			return nil, err
		}
		before := text
		if text, err = waitText(plain, func(t string) bool { return t != before && listed(t) }); err != nil {
			break // at the top
		}
		sel, _ := rw.RewindSelected(text)
		if rw.RewindMatches(sel, m.GetPrompt()) {
			if seen == m.GetSkip() {
				found = true
				break
			}
			seen++
		}
	}
	if !found {
		a.closeRewind(ctx, paneID, plain, rw)
		return nil, protocol.Errorf(protocol.CodeNotFound, "that message is not in the agent's list")
	}
	if err := a.env.host.SendKeys(ctx, paneID, []string{"enter"}); err != nil {
		return nil, err
	}
	var move int
	var code bool
	_, err = waitText(plain, func(t string) bool {
		var ok bool
		move, code, ok = rw.RewindChoice(t, m.GetRestoreCode())
		return ok
	})
	if err != nil {
		a.closeRewind(ctx, paneID, plain, rw)
		return nil, protocol.Errorf(protocol.CodeInternal, "the confirmation did not show")
	}
	keys := []string{}
	for ; move < 0; move++ {
		keys = append(keys, "up")
	}
	for ; move > 0; move-- {
		keys = append(keys, "down")
	}
	if err := a.env.host.SendKeys(ctx, paneID, append(keys, "enter")); err != nil {
		return nil, err
	}
	// Back at the prompt box, with the message in it.
	if _, err := a.waitScreenFor(ctx, paneID, ad, 10*time.Second, func(st *screen.State) bool {
		return st.InputVisible && st.Dialog == nil && st.Draft != ""
	}); err != nil {
		return nil, protocol.Errorf(protocol.CodeInternal, "went back, but the message did not come back into the prompt box")
	}
	if q, ok := ad.(agent.Queue); ok {
		if err := a.emptyBox(ctx, paneID, ad, q.ClearLineKeys()); err != nil {
			a.log.Warn("prompt box not emptied after going back", "session", sid, "err", err)
		}
	}
	a.log.Info("went back", "session", sid, "code", code)
	return &pb.Rewound{CodeRestored: code}, nil
}

// closeRewind leaves the list (Esc goes back a step at a time).
func (a *Actions) closeRewind(ctx context.Context, paneID string, plain func() (string, error), rw agent.Rewinder) {
	for range 3 {
		t, err := plain()
		if err != nil {
			return
		}
		if _, ok := rw.RewindSelected(t); !ok {
			if _, _, ok := rw.RewindChoice(t, false); !ok {
				return
			}
		}
		a.env.host.SendKeys(ctx, paneID, []string{"esc"})
		time.Sleep(300 * time.Millisecond)
	}
}

// waitText reads the screen as text until ok holds, for up to two seconds.
func waitText(read func() (string, error), ok func(string) bool) (string, error) {
	end := time.Now().Add(2 * time.Second)
	for {
		t, err := read()
		if err != nil {
			return "", err
		}
		if ok(t) {
			return t, nil
		}
		if time.Now().After(end) {
			return t, context.DeadlineExceeded
		}
		time.Sleep(80 * time.Millisecond)
	}
}
