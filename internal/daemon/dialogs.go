package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/screen"
)

const dialogScanEvery = time.Second

// Give a transcript call time to acquire its hook, or a visible form time
// to acquire its transcript call.
var formCallWait = 3 * time.Second

// ScreenDialogs turns dialogs on screen into interaction cards for sessions
// without a waiting hook (adopted sessions, sessions restored by a host
// restart, agents without hooks), and answers them by pressing keys.
//
// An agent's question form (agent.QuestionForms) makes one card for the
// whole call, read from the transcript (docs/protocol.md §7.4).
type ScreenDialogs struct {
	env     *Env
	ix      *Interactions
	actions *Actions
	log     *slog.Logger

	mu     sync.Mutex
	uplink Uplink
	open   map[string]*screenIx  // by session id
	forms  map[string]*formWatch // by session id
}

type screenIx struct {
	ix  *pb.Interaction
	rev string
	// A card for a question form: its questions, answered by
	// agent.QuestionForms; call is the agent's id for them, "" for a card
	// read off the screen.
	form      bool
	questions *pb.Questions
	call      string
	// Its answer is being typed.
	answering bool
}

// formWatch follows one session's screen, transcript and blocking hooks.
type formWatch struct {
	// Order this session's card notices. Never held while reading the
	// terminal or transcript, pressing keys, or waiting for a hook answer.
	publish sync.Mutex
	// A hook can start and finish during one screen read.
	hookVersion uint64
	handled     map[string]pb.InteractionCloseReason // until no call is waiting
	// A hook can arrive before the host's first session snapshot.
	lastUse time.Time // protected by ScreenDialogs.mu

	path  string
	watch agent.FormWatch
	// When the form came up with no call for it.
	since time.Time
	// When the scanner first saw this waiting call in the transcript.
	waiting   string
	callSince time.Time
	// A call can finish before its last screen redraws. Do not promote
	// that screen to a fresh fallback card.
	covered    *pb.Questions
	coveredRev string
	// The card answered or handed back from here: it does not come back
	// while its form leaves the screen.
	settled string
}

func NewScreenDialogs(env *Env, ix *Interactions, actions *Actions, log *slog.Logger) *ScreenDialogs {
	if log == nil {
		log = slog.Default()
	}
	d := &ScreenDialogs{env: env, ix: ix, actions: actions, log: log, open: map[string]*screenIx{}, forms: map[string]*formWatch{}}
	ix.mu.Lock()
	ix.screens = d
	ix.mu.Unlock()
	return d
}

// Pending reports whether an open screen dialog has this interaction id.
func (d *ScreenDialogs) Pending(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, o := range d.open {
		if o.ix.GetId() == id {
			return true
		}
	}
	return false
}

// SetUplink switches the hub connection and re-announces open cards.
func (d *ScreenDialogs) SetUplink(ctx context.Context, up Uplink) {
	d.mu.Lock()
	d.uplink = up
	var open []*screenIx
	for _, o := range d.open {
		open = append(open, o)
	}
	d.mu.Unlock()
	if up != nil {
		for _, o := range open {
			sid := o.ix.GetSession().GetSessionId()
			fw := d.session(sid)
			fw.publish.Lock()
			if cur, _ := d.current(sid); cur == o {
				up.Notify(ctx, opened(d.env.ID, o.ix))
			}
			fw.publish.Unlock()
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
	keep := map[string]bool{}
	for _, c := range d.env.dialogCandidates() {
		keep[c.id] = d.scanSession(ctx, c)
	}
	d.mu.Lock()
	gone := map[string]*screenIx{}
	for sid, cur := range d.open {
		if !keep[sid] {
			gone[sid] = cur
		}
	}
	for sid, fw := range d.forms {
		if _, scanned := keep[sid]; scanned || d.open[sid] != nil || time.Since(fw.lastUse) < 2*snapshotEvery {
			continue
		}
		if _, _, _, live := d.env.lookup(sid); !live && !d.ix.pendingForSession(sid) {
			delete(d.forms, sid)
		}
	}
	d.mu.Unlock()
	for sid, cur := range gone {
		d.close(ctx, sid, cur, pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_ANSWERED_LOCALLY)
	}
}

func (d *ScreenDialogs) current(sid string) (*screenIx, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	cur := d.open[sid]
	return cur, cur != nil && cur.answering
}

// Include forms still waiting for a transcript call or a card, and look
// under publish so a hook replacing a screen card cannot leave a gap.
func (d *ScreenDialogs) pendingForSession(sid string) bool {
	fw := d.session(sid)
	fw.publish.Lock()
	defer fw.publish.Unlock()
	cur, _ := d.current(sid)
	return cur != nil || !fw.since.IsZero() || fw.waiting != "" || d.ix.pendingForSession(sid)
}

// scanSession reports whether this session's card should remain open.
func (d *ScreenDialogs) scanSession(ctx context.Context, c dialogCandidate) bool {
	fw := d.session(c.id)
	fw.publish.Lock()
	version := fw.hookVersion
	cur, answering := d.current(c.id)
	checkScreen := c.scanScreen || cur != nil && cur.form || fw.covered != nil
	pending := d.ix.pendingForSession(c.id)
	fw.publish.Unlock()
	if pending || answering {
		return true
	}

	var call *agent.FormCall
	var callErr error
	if c.transcript != "" {
		if fw.path != c.transcript {
			fw.path, fw.watch = c.transcript, c.forms.WatchForms(c.transcript)
		}
		call, callErr = fw.watch.Waiting()
		if callErr != nil {
			d.log.Debug("question calls not read", "session", c.id, "err", callErr)
		}
	}
	var st *screen.State
	var err error
	if checkScreen || call != nil {
		st, err = d.actions.readScreen(ctx, c.paneID, c.adapter)
	}
	fw.publish.Lock()
	defer fw.publish.Unlock()
	if fw.hookVersion != version {
		return true // the hook took over while we read
	}
	cur, answering = d.current(c.id)
	if answering {
		return true
	}
	if c.transcript != "" && callErr == nil {
		if call == nil {
			fw.waiting = ""
			clear(fw.handled)
		} else if call.ID != fw.waiting {
			fw.waiting, fw.callSince = call.ID, time.Now()
		}
		if cur != nil && cur.call != "" && (call == nil || call.ID != cur.call) {
			// The result or next turn can arrive before the screen redraws.
			d.closeCard(ctx, c.id, cur, pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_ANSWERED_LOCALLY)
			cur = nil
		}
	}
	if err != nil {
		return true // unknown: leave the card as it is
	}
	if st == nil {
		return false
	}
	dlg := st.Dialog
	atPrompt := st.InputVisible && dlg == nil
	if call != nil && !atPrompt {
		fw.since = time.Time{}
		fw.covered = call.Questions
		if !fw.canOpen(call, dlg) {
			return cur != nil && (cur.call == call.ID || dlg != nil && cur.rev == dlg.Rev)
		}
		if dlg != nil {
			fw.coveredRev = dlg.Rev
		}
		d.formCard(ctx, c.id, call, cur)
		return true
	}
	if cur != nil && cur.call != "" && !atPrompt {
		return true // no transcript update: keep the current call's card
	}
	if fw.covered != nil && call == nil {
		if dlg != nil && (dlg.Rev == fw.coveredRev || dlg.Form != nil && formAsks(dlg, fw.covered)) {
			return false // the finished call's last screen
		}
		if dlg != nil || atPrompt {
			fw.covered, fw.coveredRev = nil, ""
		}
	}
	if dlg == nil || dlg.Form == nil {
		d.formGone(c.id, dlg == nil && call == nil)
	}
	if dlg == nil {
		return c.blocked && !atPrompt
	}
	if dlg.Form != nil && c.transcript != "" && fw.waitForCall() {
		return true
	}
	d.screenCard(ctx, c.id, dlg, cur)
	return true
}

// screenCard publishes a dialog or a single form tab read from the terminal.
func (d *ScreenDialogs) screenCard(ctx context.Context, sid string, dlg *screen.Dialog, cur *screenIx) {
	if cur != nil && cur.rev == dlg.Rev {
		return
	}
	if cur != nil {
		d.closeCard(ctx, sid, cur, pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_ANSWERED_LOCALLY)
	}
	h := sha256.Sum256([]byte(sid + "\x00" + dlg.Rev))
	ix := &pb.Interaction{
		Id:          "ix_s" + hex.EncodeToString(h[:11]),
		Session:     &pb.SessionRef{EnvId: d.env.ID, SessionId: sid},
		Via:         pb.InteractionVia_INTERACTION_VIA_SCREEN,
		State:       pb.InteractionState_INTERACTION_STATE_PENDING,
		CreatedAtMs: time.Now().UnixMilli(),
	}
	if d.settled(sid, ix.Id) {
		return
	}
	fillCard(ix, dlg)
	o := &screenIx{ix: ix, rev: dlg.Rev}
	if q := ix.GetQuestion(); q != nil && dlg.Form != nil {
		o.form, o.questions = true, q
	}
	d.openCard(ctx, sid, o)
}

// waitForCall gives a newly visible form a moment to reach the transcript.
func (fw *formWatch) waitForCall() bool {
	if fw.since.IsZero() {
		fw.since = time.Now()
	}
	return time.Since(fw.since) < formCallWait
}

func (fw *formWatch) canOpen(call *agent.FormCall, dlg *screen.Dialog) bool {
	reason, handled := fw.handled[call.ID]
	if handled && reason != pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_EXPIRED {
		return false
	}
	if dlg != nil && dlg.Form != nil && formAsks(dlg, call.Questions) {
		return true
	}
	return !handled && time.Since(fw.callSince) >= formCallWait
}

// formCard shows the whole waiting call, including tabs not yet visible.
func (d *ScreenDialogs) formCard(ctx context.Context, sid string, call *agent.FormCall, cur *screenIx) {
	id := formCardID(sid, call.ID)
	if cur != nil && cur.ix.GetId() == id {
		return
	}
	if cur != nil {
		d.closeCard(ctx, sid, cur, pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_EXPIRED)
	}
	if d.settled(sid, id) {
		return
	}
	ix := &pb.Interaction{
		Id:          id,
		Session:     &pb.SessionRef{EnvId: d.env.ID, SessionId: sid},
		Via:         pb.InteractionVia_INTERACTION_VIA_SCREEN,
		State:       pb.InteractionState_INTERACTION_STATE_PENDING,
		CreatedAtMs: time.Now().UnixMilli(),
		Title:       clipTitle(firstQuestion(call.Questions)),
		Content:     &pb.Interaction_Question{Question: call.Questions},
	}
	d.openCard(ctx, sid, &screenIx{ix: ix, form: true, questions: call.Questions, call: call.ID})
}

func (d *ScreenDialogs) openCard(ctx context.Context, sid string, o *screenIx) {
	d.mu.Lock()
	d.open[sid] = o
	up := d.uplink
	d.mu.Unlock()
	if up != nil {
		up.Notify(ctx, opened(d.env.ID, o.ix))
	}
}

func (d *ScreenDialogs) session(sid string) *formWatch {
	d.mu.Lock()
	defer d.mu.Unlock()
	fw := d.forms[sid]
	if fw == nil {
		fw = &formWatch{}
		d.forms[sid] = fw
	}
	fw.lastUse = time.Now()
	return fw
}

// formGone notes that a session's screen shows no question form; empty:
// no dialog at all, so a card settled here may come again.
func (d *ScreenDialogs) formGone(sid string, empty bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if fw := d.forms[sid]; fw != nil {
		fw.since = time.Time{}
		if empty {
			fw.settled = ""
		}
	}
}

// settled reports a card answered or handed back from here: it is not
// shown again while its form or dialog leaves the screen.
func (d *ScreenDialogs) settled(sid, id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	fw := d.forms[sid]
	return fw != nil && fw.settled == id
}

func (d *ScreenDialogs) settle(sid, id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	fw := d.forms[sid]
	if fw == nil {
		fw = &formWatch{}
		d.forms[sid] = fw
	}
	fw.settled = id
}

// formAsks tells whether the form on screen asks a call's questions.
func formAsks(dlg *screen.Dialog, qs *pb.Questions) bool {
	f := dlg.Form
	if len(qs.GetQuestions()) != len(f.Headers) {
		return false
	}
	for i, q := range qs.GetQuestions() {
		if h := strings.TrimSpace(q.GetHeader()); h != "" && !screen.SameWords(h, f.Headers[i]) {
			return false
		}
	}
	return f.Step < 0 || f.Review() || screen.SameWords(qs.GetQuestions()[f.Step].GetQuestion(), dlg.Question)
}

func formCardID(sid, call string) string {
	h := sha256.Sum256([]byte(sid + "\x00" + call))
	return "ix_q" + hex.EncodeToString(h[:11])
}

func firstQuestion(qs *pb.Questions) string {
	for _, q := range qs.GetQuestions() {
		if q.GetQuestion() != "" {
			return q.GetQuestion()
		}
	}
	return ""
}

func clipTitle(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200]) + "…"
	}
	return s
}

func (d *ScreenDialogs) close(ctx context.Context, sid string, cur *screenIx, reason pb.InteractionCloseReason) {
	fw := d.session(sid)
	fw.publish.Lock()
	defer fw.publish.Unlock()
	d.closeCard(ctx, sid, cur, reason)
}

// closeCard is called with this session's publish lock.
func (d *ScreenDialogs) closeCard(ctx context.Context, sid string, cur *screenIx, reason pb.InteractionCloseReason) {
	if o, up := d.takeCard(sid, cur); o != nil && up != nil {
		up.Notify(ctx, closed(d.env.ID, o.ix.Id, reason))
	}
}

// takeCard removes the expected card, or any screen card when a hook takes over.
func (d *ScreenDialogs) takeCard(sid string, expected *screenIx) (*screenIx, Uplink) {
	d.mu.Lock()
	defer d.mu.Unlock()
	cur := d.open[sid]
	if expected != nil && cur != expected {
		return nil, nil
	}
	delete(d.open, sid)
	return cur, d.uplink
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
		// The dialog stays in the terminal; announcing the card again would
		// only bring the hand-back back.
		d.settle(sid, cur.ix.Id)
		d.close(ctx, sid, cur, pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_HANDED_BACK)
		return true, nil
	}
	if cur.form {
		return true, d.answerForm(ctx, sid, cur, res)
	}
	choice := res.GetDialog()
	if choice == nil && res.GetPermission() == nil && res.GetAnswers() == nil {
		return true, protocol.Errorf(protocol.CodeInvalid, "a screen dialog needs a dialog choice")
	}
	paneID, ad, _, err := d.actions.paneWithApproval(ctx, sid, cur.rev)
	if err != nil {
		return true, err
	}
	// Re-read right before pressing anything: the dialog may have changed.
	st, err := d.actions.readScreen(ctx, paneID, ad)
	if err != nil || st.Dialog == nil || st.Dialog.Rev != cur.rev || (choice != nil && choice.GetRev() != cur.rev) {
		d.close(ctx, sid, cur, pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_ANSWERED_LOCALLY)
		return true, protocol.Errorf(protocol.CodePromptChanged, "the dialog changed; nothing was pressed")
	}
	if p := res.GetPermission(); p != nil && !p.GetAllow() && strings.TrimSpace(p.GetMessage()) != "" && st.Dialog.Approval != nil && st.Dialog.Approval.AllowRejectMessage {
		if denial, ok := ad.(agent.PermissionDenial); ok {
			var next string
			err := d.finishScreenAnswer(ctx, sid, cur, func() (err error) {
				next, err = denial.DenyWithReason(ctx, paneDriver{d.env.host, paneID}, st.Dialog, p.GetMessage())
				return err
			})
			if err == nil && next != "" {
				d.tell(ctx, cur.ix.GetSession(), paneID, ad, next)
			}
			return true, err
		}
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

// answerForm answers a question form's card, a question at a time, the
// screen read after every key (docs/protocol.md §7.4). Anything unexpected
// stops it; the card stays for another try.
func (d *ScreenDialogs) answerForm(ctx context.Context, sid string, cur *screenIx, res *pb.Resolution) error {
	if res.GetAnswers() == nil {
		return protocol.Errorf(protocol.CodeInvalid, "a question card takes answers")
	}
	paneID, ad, err := d.actions.pane(ctx, sid)
	if err != nil {
		return err
	}
	qf, ok := ad.(agent.QuestionForms)
	if !ok {
		return protocol.Errorf(protocol.CodeInvalid, "this agent's questions are not answered from here")
	}
	return d.finishScreenAnswer(ctx, sid, cur, func() error {
		return qf.AnswerForm(ctx, paneDriver{d.env.host, paneID}, cur.questions, res.GetAnswers().GetAnswers())
	})
}

func (d *ScreenDialogs) finishScreenAnswer(ctx context.Context, sid string, cur *screenIx, answer func() error) error {
	defer d.actions.lockTyping(sid)()
	d.mu.Lock()
	if cur.answering || d.open[sid] != cur {
		d.mu.Unlock()
		return protocol.Errorf(protocol.CodeAlreadyResolved, "the card is being answered")
	}
	cur.answering = true
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		cur.answering = false
		d.mu.Unlock()
	}()
	d.env.touch(sid)
	err := answer()
	switch {
	case err == nil:
	case errors.Is(err, screen.ErrTyping):
		return refused(pb.Refusal_REFUSAL_INPUT_DRAFT, err.Error())
	case errors.Is(err, agent.ErrNotConfirmed):
		d.log.Info("screen card not answered", "session", sid, "err", err)
		return refused(pb.Refusal_REFUSAL_NOT_CONFIRMED, err.Error())
	case errors.Is(err, agent.ErrNoSuchOption):
		return protocol.Errorf(protocol.CodeInvalid, "%v", err)
	default:
		return err
	}
	d.settle(sid, cur.ix.Id)
	d.close(ctx, sid, cur, pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_RESOLVED)
	return nil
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
	case dlg.Ask != nil, dlg.Form != nil && !dlg.Form.Review():
		// One question of a form, when its call is not to be had: the one
		// showing.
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
