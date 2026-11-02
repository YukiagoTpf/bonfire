package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/screen"
)

const dialogScanEvery = time.Second

// ScreenDialogs turns dialogs on screen into interaction cards for sessions
// without a waiting hook (adopted sessions, sessions restored by a host
// restart, agents without hooks), and answers them by pressing keys.
type ScreenDialogs struct {
	env     *Env
	ix      *Interactions
	actions *Actions
	log     *slog.Logger

	mu     sync.Mutex
	uplink Uplink
	open   map[string]*screenIx // by session id
}

type screenIx struct {
	ix  *pb.Interaction
	rev string
}

func NewScreenDialogs(env *Env, ix *Interactions, actions *Actions, log *slog.Logger) *ScreenDialogs {
	if log == nil {
		log = slog.Default()
	}
	return &ScreenDialogs{env: env, ix: ix, actions: actions, log: log, open: map[string]*screenIx{}}
}

// SetUplink switches the hub connection and re-announces open cards.
func (d *ScreenDialogs) SetUplink(ctx context.Context, up Uplink) {
	d.mu.Lock()
	d.uplink = up
	var open []*pb.Interaction
	for _, o := range d.open {
		open = append(open, o.ix)
	}
	d.mu.Unlock()
	if up != nil {
		for _, ix := range open {
			up.Notify(ctx, opened(d.env.ID, ix))
		}
	}
}

// Run scans for dialogs until ctx ends.
func (d *ScreenDialogs) Run(ctx context.Context) {
	t := time.NewTicker(dialogScanEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			d.scan(ctx)
		}
	}
}

func (d *ScreenDialogs) scan(ctx context.Context) {
	// Sessions whose open card stays: blocked ones (even if the screen
	// could not be read), and others while their dialog is on screen.
	keep := map[string]bool{}
	for _, c := range d.env.dialogCandidates() {
		sid := c.id
		if c.blocked {
			keep[sid] = true
		}
		if d.ix.pendingForSession(sid) {
			continue // a hook card covers this dialog
		}
		paneID, ad, _, live := d.env.lookup(sid)
		if !live {
			continue
		}
		st, err := d.actions.readScreen(ctx, paneID, ad)
		if err != nil {
			keep[sid] = true // unknown: leave the card as it is
			continue
		}
		if st.Dialog == nil {
			continue
		}
		keep[sid] = true
		dlg := st.Dialog
		d.mu.Lock()
		cur := d.open[sid]
		up := d.uplink
		d.mu.Unlock()
		if cur != nil && cur.rev == dlg.Rev {
			continue
		}
		if cur != nil {
			d.close(ctx, sid, cur, pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_ANSWERED_LOCALLY)
		}
		h := sha256.Sum256([]byte(sid + "\x00" + dlg.Rev))
		ix := &pb.Interaction{
			Id:          "ix_s" + hex.EncodeToString(h[:11]),
			Session:     &pb.SessionRef{EnvId: d.env.ID, SessionId: sid},
			Via:         pb.InteractionVia_INTERACTION_VIA_SCREEN,
			State:       pb.InteractionState_INTERACTION_STATE_PENDING,
			CreatedAtMs: time.Now().UnixMilli(),
		}
		fillCard(ix, dlg)
		d.mu.Lock()
		d.open[sid] = &screenIx{ix: ix, rev: dlg.Rev}
		d.mu.Unlock()
		if up != nil {
			up.Notify(ctx, opened(d.env.ID, ix))
		}
	}
	// Dialogs that went away were answered on the computer.
	d.mu.Lock()
	var gone []string
	for sid := range d.open {
		if !keep[sid] {
			gone = append(gone, sid)
		}
	}
	d.mu.Unlock()
	for _, sid := range gone {
		d.mu.Lock()
		cur := d.open[sid]
		d.mu.Unlock()
		if cur != nil {
			d.close(ctx, sid, cur, pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_ANSWERED_LOCALLY)
		}
	}
}

func (d *ScreenDialogs) close(ctx context.Context, sid string, cur *screenIx, reason pb.InteractionCloseReason) {
	d.mu.Lock()
	if d.open[sid] != cur {
		d.mu.Unlock()
		return
	}
	delete(d.open, sid)
	up := d.uplink
	d.mu.Unlock()
	if up != nil {
		up.Notify(ctx, closed(d.env.ID, cur.ix.Id, reason))
	}
}

// Resolve answers a screen card. handled is false if the id is not ours.
func (d *ScreenDialogs) Resolve(ctx context.Context, id string, res *pb.Resolution) (handled bool, err error) {
	d.mu.Lock()
	var sid string
	var cur *screenIx
	for s, o := range d.open {
		if o.ix.Id == id {
			sid, cur = s, o
		}
	}
	d.mu.Unlock()
	if cur == nil {
		return false, nil
	}
	if res.GetHandBack() != nil {
		d.close(ctx, sid, cur, pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_HANDED_BACK)
		return true, nil
	}
	choice := res.GetDialog()
	if choice == nil && res.GetPermission() == nil && res.GetAnswers() == nil {
		return true, protocol.Errorf(protocol.CodeInvalid, "a screen dialog needs a dialog choice")
	}
	paneID, ad, err := d.actions.pane(ctx, sid)
	if err != nil {
		return true, err
	}
	// Re-read right before pressing anything: the dialog may have changed.
	st, err := d.actions.readScreen(ctx, paneID, ad)
	if err != nil || st.Dialog == nil || st.Dialog.Rev != cur.rev || (choice != nil && choice.GetRev() != cur.rev) {
		d.close(ctx, sid, cur, pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_ANSWERED_LOCALLY)
		return true, protocol.Errorf(protocol.CodePromptChanged, "the dialog changed; nothing was pressed")
	}
	keys, text, then, err := dialogKeys(st.Dialog, res)
	if errors.Is(err, screen.ErrTyping) {
		return true, refused(pb.Refusal_REFUSAL_INPUT_DRAFT, err.Error())
	}
	if err != nil {
		return true, protocol.Errorf(protocol.CodeInvalid, "%v", err)
	}
	d.env.touch(sid)
	if len(keys) > 0 {
		if err := d.env.host.SendKeys(ctx, paneID, keys); err != nil {
			return true, err
		}
	}
	if text != "" {
		time.Sleep(200 * time.Millisecond)
		if err := d.env.host.SendInput(ctx, paneID, text, []string{"enter"}); err != nil {
			return true, err
		}
	}
	d.close(ctx, sid, cur, pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_RESOLVED)
	if then != "" {
		d.tell(ctx, cur.ix.GetSession(), paneID, ad, then)
	}
	return true, nil
}

// dialogKeys turns an answer into keys to press, then words to type and
// Enter, and a message to send once the dialog is gone.
func dialogKeys(dlg *screen.Dialog, res *pb.Resolution) (keys []string, text, then string, err error) {
	switch {
	case res.GetDialog() != nil:
		choice := res.GetDialog()
		if keys, err = dlg.KeysFor(choice.GetOptionKey()); err != nil {
			return nil, "", "", err
		}
		if optionKind(dlg, choice.GetOptionKey()) == "type_something" {
			text = choice.GetText()
		}
		return keys, text, "", nil
	case res.GetPermission() != nil && dlg.Approval != nil:
		key, then, err := dlg.Approval.Choose(res.GetPermission())
		if err != nil {
			return nil, "", "", err
		}
		keys, err = dlg.KeysFor(key)
		return keys, "", then, err
	case res.GetAnswers() != nil && dlg.Ask != nil:
		as := res.GetAnswers().GetAnswers()
		if len(as) != 1 {
			return nil, "", "", errors.New("the question takes one answer")
		}
		keys, text, err = dlg.AnswerKeys(as[0])
		return keys, text, "", err
	}
	return nil, "", "", errors.New("the answer does not fit the card")
}

// tell sends a denial's reason as the next message, once the dialog is
// gone. The denial stands either way; a reason that cannot go (another
// dialog came up) is only logged.
func (d *ScreenDialogs) tell(ctx context.Context, ref *pb.SessionRef, paneID string, ad agent.Adapter, reason string) {
	deadline := time.Now().Add(agent.ScreenWait)
	for {
		st, err := d.actions.readScreen(ctx, paneID, ad)
		if err == nil && st.Dialog == nil && st.InputVisible {
			break
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			d.log.Warn("denial's reason not sent: the prompt box did not come back", "session", ref.GetSessionId())
			return
		}
		time.Sleep(agent.ScreenPoll)
	}
	if _, err := d.actions.SendMessage(ctx, &pb.SendMessage{Session: ref, Text: reason}); err != nil {
		d.log.Warn("denial's reason not sent", "session", ref.GetSessionId(), "err", err)
	}
}

// fillCard sets a screen card's title and content: a permission card for
// an approval, a question card for a question of the agent's own form,
// the generic dialog card otherwise.
func fillCard(ix *pb.Interaction, dlg *screen.Dialog) {
	switch {
	case dlg.Approval != nil:
		p := dlg.Approval.Proto()
		ix.Title = p.GetToolName()
		if p.GetSummary() != "" {
			ix.Title += ": " + p.GetSummary()
		}
		ix.Content = &pb.Interaction_Permission{Permission: p}
	case dlg.Ask != nil:
		ix.Title = firstNonEmpty(dlg.Question, dlg.Header)
		ix.Content = &pb.Interaction_Question{Question: dlg.Questions()}
	default:
		ix.Title = firstNonEmpty(dlg.Question, dlg.Header)
		ix.Content = &pb.Interaction_Dialog{Dialog: dlg.Proto()}
	}
}

func optionKind(dlg interface{ Proto() *pb.Dialog }, key string) string {
	for _, o := range dlg.Proto().GetOptions() {
		if o.GetKey() == key {
			return o.GetKind()
		}
	}
	return ""
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}
