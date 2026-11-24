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
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/screen"
)

const dialogScanEvery = time.Second

// The transcript gets a question call as its form comes up; a form with no
// call for it gets the card read off the screen after this (a variable for
// tests).
var formCallWait = 3 * time.Second

// ScreenDialogs turns dialogs on screen into interaction cards for sessions
// without a waiting hook (adopted sessions, sessions restored by a host
// restart, agents without hooks), and answers them by pressing keys.
//
// An agent's question form (agent.QuestionForms) makes one card for the
// whole call, read from the transcript, that stays while the form is on
// screen, from question to question (docs/protocol.md §7.4).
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

// formWatch follows a session's transcript for the call of the form on
// screen.
type formWatch struct {
	path  string
	watch agent.FormWatch
	// When the form came up with no call for it.
	since time.Time
	// The card answered or handed back from here: it does not come back
	// while its form leaves the screen.
	settled string
}

func NewScreenDialogs(env *Env, ix *Interactions, actions *Actions, log *slog.Logger) *ScreenDialogs {
	if log == nil {
		log = slog.Default()
	}
	return &ScreenDialogs{env: env, ix: ix, actions: actions, log: log, open: map[string]*screenIx{}, forms: map[string]*formWatch{}}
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
	cands := d.env.dialogCandidates()
	seen := map[string]bool{}
	for _, c := range cands {
		seen[c.id] = true
	}
	// A form's card stays while the form is on screen, whatever herdr says
	// of the session meanwhile (docs/ui-polish.md F17).
	d.mu.Lock()
	for sid, o := range d.open {
		if o.form && !seen[sid] {
			cands = append(cands, dialogCandidate{id: sid})
			seen[sid] = true
		}
	}
	d.mu.Unlock()
	// herdr may still say "working" a moment after a form came up: a
	// question call waiting in the transcript is reason enough to look.
	for _, fc := range d.env.formCandidates() {
		if seen[fc.id] {
			continue
		}
		if call, _ := d.formWatch(fc.id, fc.transcript, fc.forms).watch.Waiting(); call != nil {
			cands = append(cands, dialogCandidate{id: fc.id})
		}
	}
	for _, c := range cands {
		sid := c.id
		if c.blocked {
			keep[sid] = true
		}
		if d.ix.pendingForSession(sid) {
			continue // a hook card covers this dialog
		}
		paneID, ad, ident, live := d.env.lookup(sid)
		if !live {
			continue
		}
		d.mu.Lock()
		cur := d.open[sid]
		up := d.uplink
		d.mu.Unlock()
		if cur != nil && cur.answering {
			keep[sid] = true // its keys are being pressed
			continue
		}
		st, err := d.actions.readScreen(ctx, paneID, ad)
		if err != nil {
			keep[sid] = true // unknown: leave the card as it is
			continue
		}
		if st.Dialog == nil || st.Dialog.Form == nil {
			d.formGone(sid, st.Dialog == nil)
		}
		if st.Dialog == nil {
			continue
		}
		keep[sid] = true
		dlg := st.Dialog
		if dlg.Form != nil && d.formCard(ctx, sid, ad, ident, dlg, cur) {
			continue
		}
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
		o := &screenIx{ix: ix, rev: dlg.Rev}
		if q := ix.GetQuestion(); q != nil && dlg.Form != nil {
			o.form, o.questions = true, q
		}
		if d.settled(sid, ix.Id) {
			continue
		}
		d.mu.Lock()
		d.open[sid] = o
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
	d.mu.Lock()
	for sid := range d.forms {
		if _, _, _, live := d.env.lookup(sid); !live {
			delete(d.forms, sid)
		}
	}
	d.mu.Unlock()
}

// formCard keeps a session's card for the question form on screen: one
// card for the call the transcript has for it. It reports false when the
// form should get a card read off the screen instead.
func (d *ScreenDialogs) formCard(ctx context.Context, sid string, ad agent.Adapter, ident *agent.Identity, dlg *screen.Dialog, cur *screenIx) bool {
	qf, ok := ad.(agent.QuestionForms)
	if !ok || ident == nil || ident.Transcript == "" {
		return false
	}
	fw := d.formWatch(sid, ident.Transcript, qf)
	call, err := fw.watch.Waiting()
	if err != nil {
		d.log.Debug("question calls not read", "session", sid, "err", err)
	}
	now := time.Now()
	if call != nil && formAsks(dlg, call.Questions) {
		d.mu.Lock()
		fw.since = time.Time{}
		d.mu.Unlock()
		id := formCardID(sid, call.ID)
		if cur != nil && cur.ix.GetId() == id {
			return true
		}
		if cur != nil {
			// The card read off the screen gives way.
			d.close(ctx, sid, cur, pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_EXPIRED)
		}
		if d.settled(sid, id) {
			return true
		}
		ix := &pb.Interaction{
			Id:          id,
			Session:     &pb.SessionRef{EnvId: d.env.ID, SessionId: sid},
			Via:         pb.InteractionVia_INTERACTION_VIA_SCREEN,
			State:       pb.InteractionState_INTERACTION_STATE_PENDING,
			CreatedAtMs: now.UnixMilli(),
			Title:       clipTitle(firstQuestion(call.Questions)),
			Content:     &pb.Interaction_Question{Question: call.Questions},
		}
		d.mu.Lock()
		d.open[sid] = &screenIx{ix: ix, form: true, questions: call.Questions, call: call.ID}
		up := d.uplink
		d.mu.Unlock()
		if up != nil {
			up.Notify(ctx, opened(d.env.ID, ix))
		}
		return true
	}
	// No call for it yet: the transcript gets it as the form comes up.
	d.mu.Lock()
	defer d.mu.Unlock()
	if fw.since.IsZero() {
		fw.since = now
	}
	return now.Sub(fw.since) < formCallWait
}

// formWatch returns the watch on a session's transcript.
func (d *ScreenDialogs) formWatch(sid, transcript string, qf agent.QuestionForms) *formWatch {
	d.mu.Lock()
	defer d.mu.Unlock()
	fw := d.forms[sid]
	if fw == nil || fw.watch == nil || fw.path != transcript {
		settled := ""
		if fw != nil {
			settled = fw.settled
		}
		fw = &formWatch{path: transcript, watch: qf.WatchForms(transcript), settled: settled}
		d.forms[sid] = fw
	}
	return fw
}

// formCandidate is a session at work whose questions come as a form.
type formCandidate struct {
	id, transcript string
	forms          agent.QuestionForms
}

func (e *Env) formCandidates() []formCandidate {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []formCandidate
	for id, s := range e.sessions {
		qf, ok := s.adapter.(agent.QuestionForms)
		// Not by herdr's word: it has said "working", "done" and "idle"
		// while a form was up (F17).
		if !ok || !s.live || s.status == herdr.StatusBlocked || s.ident == nil || s.ident.Transcript == "" {
			continue
		}
		out = append(out, formCandidate{id: id, transcript: s.ident.Transcript, forms: qf})
	}
	return out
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
	err = qf.AnswerForm(ctx, paneDriver{d.env.host, paneID}, cur.questions, res.GetAnswers().GetAnswers())
	switch {
	case err == nil:
	case errors.Is(err, screen.ErrTyping):
		return refused(pb.Refusal_REFUSAL_INPUT_DRAFT, err.Error())
	case errors.Is(err, agent.ErrNotConfirmed):
		d.log.Info("question form not answered", "session", sid, "err", err)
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
