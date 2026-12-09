package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const (
	askScanEvery = time.Second
	// An answer typed from here that has not reached the transcript by
	// then did not go through: the card comes back.
	askAnswerGrace = 2 * time.Minute
)

// AskCards turns the questions an agent asks without stopping (Codex's
// async questions) into question cards, and answers them with a message in
// the agent's own format (docs/protocol.md §7.3). The questions wait in
// the transcript, so the cards come and go with it.
type AskCards struct {
	env     *Env
	actions *Actions
	log     *slog.Logger

	mu       sync.Mutex
	uplink   Uplink
	sessions map[string]*askSession
}

type askSession struct {
	path  string
	watch agent.QuestionWatch
	ad    agent.AsyncQuestions
	open  map[string]*askCard // by interaction id
	// Questions answered from here (when) or handed back (zero time): no
	// card while the transcript still has them waiting.
	settled map[string]time.Time
}

type askCard struct {
	ix        *pb.Interaction
	questions []agent.AsyncQuestion
}

func NewAskCards(env *Env, actions *Actions, log *slog.Logger) *AskCards {
	if log == nil {
		log = slog.Default()
	}
	return &AskCards{env: env, actions: actions, log: log, sessions: map[string]*askSession{}}
}

// Pending reports whether an open async-question card has this interaction id.
func (c *AskCards) Pending(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, s := range c.sessions {
		if s.open[id] != nil {
			return true
		}
	}
	return false
}

func (c *AskCards) pendingForSession(sid string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.sessions[sid]
	return s != nil && len(s.open) != 0
}

// SetUplink switches the hub connection and re-announces open cards.
func (c *AskCards) SetUplink(ctx context.Context, up Uplink) {
	c.mu.Lock()
	c.uplink = up
	var open []*pb.Interaction
	for _, s := range c.sessions {
		for _, k := range s.open {
			open = append(open, k.ix)
		}
	}
	c.mu.Unlock()
	if up != nil {
		for _, ix := range open {
			up.Notify(ctx, opened(c.env.ID, ix))
		}
	}
}

// Run follows the transcripts until ctx ends.
func (c *AskCards) Run(ctx context.Context) {
	t := time.NewTicker(askScanEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			c.scan(ctx)
		}
	}
}

// askCandidate is a running session of an agent with async questions.
type askCandidate struct {
	id, transcript string
	ad             agent.AsyncQuestions
}

func (e *Env) askCandidates() []askCandidate {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []askCandidate
	for id, s := range e.sessions {
		ad, ok := s.adapter.(agent.AsyncQuestions)
		if !ok || !s.live || s.ident == nil || s.ident.Transcript == "" {
			continue
		}
		out = append(out, askCandidate{id: id, transcript: s.ident.Transcript, ad: ad})
	}
	return out
}

func (c *AskCards) scan(ctx context.Context) {
	live := map[string]bool{}
	for _, cand := range c.env.askCandidates() {
		live[cand.id] = true
		c.mu.Lock()
		s := c.sessions[cand.id]
		if s == nil || s.path != cand.transcript {
			if s != nil {
				c.mu.Unlock()
				c.closeAll(ctx, cand.id, pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_SESSION_GONE)
				c.mu.Lock()
			}
			s = &askSession{path: cand.transcript, watch: cand.ad.WatchQuestions(cand.transcript), ad: cand.ad,
				open: map[string]*askCard{}, settled: map[string]time.Time{}}
			c.sessions[cand.id] = s
		}
		c.mu.Unlock()
		waiting, err := s.watch.Waiting()
		if err != nil {
			c.log.Debug("async questions not read", "session", cand.id, "err", err)
			continue
		}
		c.sync(ctx, cand.id, s, waiting)
	}
	c.mu.Lock()
	var gone []string
	for id := range c.sessions {
		if !live[id] {
			gone = append(gone, id)
		}
	}
	c.mu.Unlock()
	for _, id := range gone {
		c.closeAll(ctx, id, pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_SESSION_GONE)
		c.mu.Lock()
		delete(c.sessions, id)
		c.mu.Unlock()
	}
}

// sync makes a session's cards match its waiting questions: one card for
// the questions asked together, minus those answered or handed back here.
func (c *AskCards) sync(ctx context.Context, sid string, s *askSession, waiting []agent.AsyncQuestion) {
	now := time.Now()
	want := map[string]*askCard{}
	var order []string
	c.mu.Lock()
	still := map[string]bool{}
	for _, q := range waiting {
		still[q.ID] = true
	}
	for id, at := range s.settled {
		if !still[id] || (!at.IsZero() && now.Sub(at) > askAnswerGrace) {
			delete(s.settled, id)
		}
	}
	groups := map[string][]agent.AsyncQuestion{}
	for _, q := range waiting {
		if _, ok := s.settled[q.ID]; ok {
			continue
		}
		if _, ok := groups[q.Group]; !ok {
			order = append(order, q.Group)
		}
		groups[q.Group] = append(groups[q.Group], q)
	}
	for _, g := range order {
		k := c.card(sid, groups[g], now)
		want[k.ix.Id] = k
	}
	var closing, opening []*pb.Interaction
	for id, k := range s.open {
		if want[id] == nil {
			closing = append(closing, k.ix)
			delete(s.open, id)
		}
	}
	for id, k := range want {
		if s.open[id] == nil {
			s.open[id] = k
			opening = append(opening, k.ix)
		}
	}
	up := c.uplink
	c.mu.Unlock()
	if up == nil {
		return
	}
	// Gone from the transcript: answered on the computer, or the user moved on.
	for _, ix := range closing {
		up.Notify(ctx, closed(c.env.ID, ix.Id, pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_ANSWERED_LOCALLY))
	}
	for _, ix := range opening {
		up.Notify(ctx, opened(c.env.ID, ix))
	}
}

// card builds the card for questions asked together. Its id follows the
// questions still waiting: answering some on the computer makes a new card
// with the rest.
func (c *AskCards) card(sid string, qs []agent.AsyncQuestion, now time.Time) *askCard {
	h := sha256.New()
	h.Write([]byte(sid))
	out := &pb.Questions{}
	for _, q := range qs {
		h.Write([]byte("\x00" + q.ID))
		pq := &pb.Question{Question: q.Title}
		for _, o := range q.Options {
			pq.Options = append(pq.Options, &pb.QuestionOption{Label: o})
		}
		out.Questions = append(out.Questions, pq)
	}
	title := strings.TrimSpace(qs[0].Title)
	if r := []rune(title); len(r) > 200 {
		title = string(r[:200]) + "…"
	}
	return &askCard{questions: qs, ix: &pb.Interaction{
		Id:          "ix_a" + hex.EncodeToString(h.Sum(nil)[:11]),
		Session:     &pb.SessionRef{EnvId: c.env.ID, SessionId: sid},
		Via:         pb.InteractionVia_INTERACTION_VIA_TRANSCRIPT,
		State:       pb.InteractionState_INTERACTION_STATE_PENDING,
		CreatedAtMs: now.UnixMilli(),
		Title:       title,
		Content:     &pb.Interaction_Question{Question: out},
	}}
}

func (c *AskCards) closeAll(ctx context.Context, sid string, reason pb.InteractionCloseReason) {
	c.mu.Lock()
	s := c.sessions[sid]
	var ids []string
	if s != nil {
		for id := range s.open {
			ids = append(ids, id)
		}
		s.open = map[string]*askCard{}
	}
	up := c.uplink
	c.mu.Unlock()
	if up != nil {
		for _, id := range ids {
			up.Notify(ctx, closed(c.env.ID, id, reason))
		}
	}
}

// find returns an open card and its session.
func (c *AskCards) find(id string) (string, *askSession, *askCard) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for sid, s := range c.sessions {
		if k := s.open[id]; k != nil {
			return sid, s, k
		}
	}
	return "", nil, nil
}

// settle closes a card and keeps its questions from coming back while
// they wait; answered is false for a card handed back.
func (c *AskCards) settle(ctx context.Context, s *askSession, k *askCard, ids []string, answered bool, reason pb.InteractionCloseReason) {
	at := time.Time{}
	if answered {
		at = time.Now()
	}
	c.mu.Lock()
	for _, id := range ids {
		s.settled[id] = at
	}
	delete(s.open, k.ix.Id)
	up := c.uplink
	c.mu.Unlock()
	if up != nil {
		up.Notify(ctx, closed(c.env.ID, k.ix.Id, reason))
	}
}

// Resolve answers an async question card. handled is false if the id is
// not ours.
func (c *AskCards) Resolve(ctx context.Context, id string, res *pb.Resolution) (handled bool, err error) {
	sid, s, k := c.find(id)
	if k == nil {
		return false, nil
	}
	var all []string
	for _, q := range k.questions {
		all = append(all, q.ID)
	}
	if res.GetHandBack() != nil {
		c.settle(ctx, s, k, all, false, pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_HANDED_BACK)
		return true, nil
	}
	if res.GetAnswers() == nil {
		return true, protocol.Errorf(protocol.CodeInvalid, "a question card takes answers")
	}
	answers := map[string]string{}
	var ids []string
	for _, a := range res.GetAnswers().GetAnswers() {
		for _, q := range k.questions {
			if q.Title != a.GetQuestion() {
				continue
			}
			parts := append([]string(nil), a.GetSelected()...)
			if t := strings.TrimSpace(a.GetText()); t != "" {
				parts = append(parts, t)
			}
			if ans := strings.Join(parts, ", "); ans != "" {
				answers[q.ID] = ans
				ids = append(ids, q.ID)
			}
		}
	}
	if len(ids) == 0 {
		return true, protocol.Errorf(protocol.CodeInvalid, "no answer to any of the questions")
	}
	if err := c.actions.sendAnswer(ctx, sid, s.ad.AnswerMessage(k.questions, answers)); err != nil {
		if !typedNothing(err) {
			// It may have gone in: close the card so neither a hub resend
			// nor a second answer types it again.
			c.settle(ctx, s, k, ids, true, pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_RESOLVED)
		}
		return true, err
	}
	c.env.noteRemote(sid)
	// Questions left unanswered come back as a card of their own.
	c.settle(ctx, s, k, ids, true, pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_RESOLVED)
	return true, nil
}

// sendAnswer types an answer into the agent's prompt box, as SendMessage
// does, but also while herdr counts the agent as blocked: Codex is, while
// a question waits, and herdr will not prompt a blocked agent. Then the
// answer is pasted and Enter pressed apart.
func (a *Actions) sendAnswer(ctx context.Context, sid, text string) error {
	defer a.lockTyping(sid)()
	if a.cfg != nil && a.cfg.Policy.DisableSend {
		return protocol.Errorf(protocol.CodeForbidden, "sending is disabled on this machine")
	}
	paneID, ad, transcript, err := a.paneWithTranscript(ctx, sid)
	if err != nil {
		return err
	}
	st, _, err := a.promptBox(ctx, paneID, ad)
	if err != nil {
		return err
	}
	if st == nil {
		return refused(pb.Refusal_REFUSAL_DIALOG_OPEN, "the prompt box is not on screen")
	}
	if st.Draft != "" {
		return draftRefusal(st)
	}
	check := a.deliveryCheck(sid, paneID, ad, transcript, text, nil)
	if err := check.begin(ctx, false); err != nil {
		return err
	}
	a.env.touch(sid)
	_, err = a.env.host.AgentPrompt(ctx, paneID, text)
	if herdr.IsCode(err, "agent_blocked") {
		if err = a.env.host.SendInput(ctx, paneID, text, nil); err == nil {
			time.Sleep(imagePasteSettle)
			err = a.env.host.SendKeys(ctx, paneID, []string{"enter"})
		}
	}
	if err != nil {
		return &protocol.Error{Msg: &pb.Error{
			Code: protocol.CodeRefused, Message: "typing failed midway", InFlight: true,
			Detail: &pb.Error_Refusal{Refusal: &pb.SendRefusal{Delivery: pb.Delivery_DELIVERY_UNKNOWN}}}}
	}
	return check.verifyDelivery(ctx)
}
