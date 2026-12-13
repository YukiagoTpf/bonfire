package hub

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Briefs and the home page (docs/protocol.md §5.7): the hub keeps each
// session's brief, puts each turn's digest on its turn, and works out
// where each session belongs on the home page (SessionSummary.attention)
// for all apps, pushes and Telegram alike. It archives quiet sessions by
// its rules, which the owner changes.

// Default rules, until the owner changes them.
const (
	defaultArchiveIdleHours     = 24
	defaultArchiveTests         = true
	defaultEscalateAfterMinutes = 10
)

// Limits on what a rule may say.
const (
	maxArchiveIdleHours     = 24 * 365
	maxEscalateAfterMinutes = 7 * 24 * 60
)

// Limits on a brief's fields, in characters, and on a turn's digest.
const (
	maxBriefLine = 120
	maxBriefLong = 300
	maxDigest    = 200
)

const (
	metaAttentionRules = "attention_rules"
	// Sessions the user brought back from the archive, and when: the
	// automatic rules leave them be until something new happens.
	metaAttentionKept = "attention_kept"
	maxKept           = 1000
)

// attnState is what the hub keeps of a session for its attention apart
// from its summary.
type attnState struct {
	// The latest ended turn failed (an API error ended it); known once the
	// turns were seen or read from the store.
	failed, failedKnown bool
	// The turn digest put on a turn already, so reports that repeat it do
	// not touch the store.
	digestSeq uint64
	digest    string
}

func (h *Hub) attnLocked(skey string) *attnState {
	if h.attn == nil {
		h.attn = map[string]*attnState{}
	}
	a := h.attn[skey]
	if a == nil {
		a = &attnState{}
		h.attn[skey] = a
	}
	return a
}

// --- rules

func defaultAttentionRules() *pb.AttentionRules {
	return &pb.AttentionRules{
		ArchiveIdleHours: defaultArchiveIdleHours, ArchiveTests: defaultArchiveTests, EscalateAfterMinutes: defaultEscalateAfterMinutes,
	}
}

// attentionRulesLocked returns the hub's rules; the caller must not
// change them. Other parts of the hub read escalate_after_minutes here.
func (h *Hub) attentionRulesLocked() *pb.AttentionRules {
	if h.rules != nil {
		return h.rules
	}
	h.rules = defaultAttentionRules()
	if v, err := h.store.Meta(metaAttentionRules); err == nil && v != "" {
		r := &pb.AttentionRules{}
		if err := protojson.Unmarshal([]byte(v), r); err == nil {
			h.rules = r
		} else {
			h.log.Warn("attention rules unreadable; using the defaults", "err", err)
		}
	} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
		h.log.Warn("reading attention rules failed", "err", err)
	}
	return h.rules
}

// escalateAfterRuleLocked is the rules' escalate_after_minutes, for the
// teams' cards (teamState.escalateAfter); 0: never.
func (h *Hub) escalateAfterRuleLocked() time.Duration {
	return time.Duration(h.attentionRulesLocked().GetEscalateAfterMinutes()) * time.Minute
}

// AttentionRules returns a copy of the hub's rules.
func (h *Hub) AttentionRules() *pb.AttentionRules {
	h.mu.Lock()
	defer h.mu.Unlock()
	return proto.Clone(h.attentionRulesLocked()).(*pb.AttentionRules)
}

// setAttentionRules stores the owner's rules and applies them now.
func (h *Hub) setAttentionRules(r *pb.AttentionRules) error {
	if r.GetArchiveIdleHours() > maxArchiveIdleHours || r.GetEscalateAfterMinutes() > maxEscalateAfterMinutes {
		return protocol.Errorf(protocol.CodeInvalid, "rule out of range")
	}
	r = &pb.AttentionRules{ArchiveIdleHours: r.GetArchiveIdleHours(), ArchiveTests: r.GetArchiveTests(), EscalateAfterMinutes: r.GetEscalateAfterMinutes()}
	b, err := protojson.MarshalOptions{EmitUnpopulated: true}.Marshal(r)
	if err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.store.SetMeta(metaAttentionRules, string(b)); err != nil {
		return err
	}
	h.rules = r
	h.sweepAttentionLocked()
	return nil
}

// --- kept: brought back from the archive

func (h *Hub) keptLocked() map[string]int64 {
	if h.kept != nil {
		return h.kept
	}
	h.kept = map[string]int64{}
	if v, err := h.store.Meta(metaAttentionKept); err == nil && v != "" {
		if err := json.Unmarshal([]byte(v), &h.kept); err != nil {
			h.kept = map[string]int64{}
		}
	}
	return h.kept
}

func (h *Hub) keepLocked(skey string, at int64) {
	kept := h.keptLocked()
	kept[skey] = at
	if len(kept) > maxKept {
		keys := slices.Collect(maps.Keys(kept))
		slices.SortFunc(keys, func(a, b string) int { return cmp.Compare(kept[a], kept[b]) })
		for _, k := range keys[:len(keys)-maxKept] {
			delete(kept, k)
		}
	}
	b, _ := json.Marshal(kept)
	if err := h.store.SetMeta(metaAttentionKept, string(b)); err != nil {
		h.log.Warn("keeping a session out of the archive failed", "err", err)
	}
}

// --- attention

func paneUnverified(s *pb.SessionSummary) bool {
	return s.GetHostStatus() == pb.HostStatus_HOST_STATUS_PANE_UNVERIFIED
}

func (h *Hub) paneUnverifiedLocked(key string) bool {
	s := h.sessions[key]
	return s != nil && paneUnverified(s.sum)
}

// attentionLocked works out where a session belongs (docs/protocol.md
// §5.7), in order: waiting on the user, in a team, archived, working, new,
// quiet; muted ones only show when they wait on the user.
func (h *Hub) attentionLocked(skey string, s *pb.SessionSummary) pb.Attention {
	if h.waitsOnUserLocked(skey, s) {
		return pb.Attention_ATTENTION_WAITING_ON_YOU
	}
	if s.FinishedAtMs != 0 && s.ArchivedAtMs != 0 {
		return pb.Attention_ATTENTION_ARCHIVED
	}
	if s.Role == pb.SessionRole_SESSION_ROLE_WORKER && !s.TakenOver {
		return pb.Attention_ATTENTION_TEAM
	}
	if s.ArchivedAtMs != 0 || s.DoneAtMs != 0 {
		return pb.Attention_ATTENTION_ARCHIVED
	}
	var a pb.Attention
	switch {
	case s.State == pb.SessionState_SESSION_STATE_WORKING:
		a = pb.Attention_ATTENTION_RUNNING
	case s.LastTurnEndedAtMs > 0 && s.SeenAtMs < s.LastTurnEndedAtMs:
		a = pb.Attention_ATTENTION_NEW
	default:
		a = pb.Attention_ATTENTION_QUIET
	}
	if s.Muted {
		a = pb.Attention_ATTENTION_QUIET
	}
	return a
}

// waitsOnUserLocked includes user cards, escalations, trouble, worktree
// cleanup, failed turns, and hosts blocked without a card.
func (h *Hub) waitsOnUserLocked(skey string, s *pb.SessionSummary) bool {
	if paneUnverified(s) {
		return false
	}
	if s.Escalation != nil && !h.paneUnverifiedLocked(sessionKey(s.Escalation.From)) ||
		userTrouble(s) || s.GetWorktree().GetState() == worktreeAsk {
		return true
	}
	if s.State == pb.SessionState_SESSION_STATE_OFFLINE {
		return false // nothing to answer there now
	}
	handled := false
	for _, it := range h.ixs {
		if it.ix.State != pb.InteractionState_INTERACTION_STATE_PENDING || sessionKey(it.ix.GetSession()) != skey {
			continue
		}
		if it.ix.HandledBy == nil {
			return true
		}
		handled = true
	}
	if s.HostStatus == pb.HostStatus_HOST_STATUS_BLOCKED && !handled {
		return true
	}
	return s.State != pb.SessionState_SESSION_STATE_WORKING && h.lastTurnFailedLocked(skey)
}

// lastTurnFailedLocked tells whether the session's latest turn ended in
// an API error, reading it from the store the first time.
func (h *Hub) lastTurnFailedLocked(skey string) bool {
	a := h.attnLocked(skey)
	if !a.failedKnown {
		a.failedKnown = true
		if turns, err := h.store.Turns(skey, 0, 1); err == nil && len(turns) == 1 {
			a.failed = turnFailed(turns[0])
		}
	}
	return a.failed
}

// turnFailed: an ended turn whose last step is an API error.
func turnFailed(t *pb.Turn) bool {
	if t.State == pb.TurnState_TURN_STATE_RUNNING || t.Abandoned || len(t.Steps) == 0 {
		return false
	}
	last := t.Steps[len(t.Steps)-1]
	return last.Kind == pb.StepKind_STEP_KIND_NOTICE && last.ApiError != nil
}

// noteTurnsLocked follows the turns an items report changed: whether the
// latest failed.
func (h *Hub) noteTurnsLocked(skey string, turns []*pb.Turn, rewritten bool) {
	a := h.attnLocked(skey)
	if rewritten {
		a.digestSeq, a.digest = 0, ""
	}
	if n := len(turns); n > 0 {
		a.failed, a.failedKnown = turnFailed(turns[n-1]), true
	}
}

// unarchiveOnTurn brings an archived session back when a new turn starts
// in items.
func unarchiveOnTurn(s *pb.SessionSummary, items []*pb.Item) {
	if s.ArchivedAtMs == 0 {
		return
	}
	for _, it := range items {
		if it.TurnStart {
			s.ArchivedAtMs = 0
			return
		}
	}
}

// attendLocked sets a session's attention, archiving it first when the
// rules say so. It reports whether the summary changed.
func (h *Hub) attendLocked(s *pb.SessionSummary) bool {
	if s.GetRef() == nil {
		return false
	}
	skey := sessionKey(s.Ref)
	before, archived := s.Attention, s.ArchivedAtMs
	a := h.attentionLocked(skey, s)
	if s.ArchivedAtMs == 0 && s.DoneAtMs == 0 && h.archivesLocked(skey, s, a) {
		s.ArchivedAtMs = h.now().UnixMilli()
		a = h.attentionLocked(skey, s)
	}
	s.Attention = a
	return s.Attention != before || s.ArchivedAtMs != archived
}

// archivesLocked tells whether the rules archive a session that is new or
// quiet now: an ended test or chat, or one quiet too long. One the user
// brought back stays until something new happens.
func (h *Hub) archivesLocked(skey string, s *pb.SessionSummary, a pb.Attention) bool {
	if a != pb.Attention_ATTENTION_QUIET && a != pb.Attention_ATTENTION_NEW {
		return false
	}
	r := h.attentionRulesLocked()
	last := max(s.UpdatedAtMs, s.LastTurnEndedAtMs)
	kept := h.keptLocked()[skey]
	if kept >= last && kept != 0 {
		return false
	}
	if r.ArchiveTests && s.HostStatus == pb.HostStatus_HOST_STATUS_NOT_RUNNING {
		if k := s.GetBrief().GetKind(); k == pb.BriefKind_BRIEF_KIND_TEST || k == pb.BriefKind_BRIEF_KIND_CHAT {
			return true
		}
	}
	// Seen or not: news nobody looked at for a day is not news any more
	// (sessions that ended days ago stayed on the home page).
	if r.ArchiveIdleHours == 0 || s.State == pb.SessionState_SESSION_STATE_WORKING || last == 0 {
		return false
	}
	return h.now().Sub(time.UnixMilli(max(last, kept))) >= time.Duration(r.ArchiveIdleHours)*time.Hour
}

// attendAllLocked prepares a batch for publishing: every session in it
// gets its attention, and the sessions of the cards in it too, as a card
// moves its session.
func (h *Hub) attendAllLocked(objs []proto.Message) []proto.Message {
	var more []proto.Message
	for _, o := range objs {
		switch m := o.(type) {
		case *pb.SessionSummary:
			h.attendLocked(m)
		case *pb.Interaction:
			if s := h.sessions[sessionKey(m.GetSession())]; s != nil && !slices.Contains(objs, proto.Message(s.sum)) && !slices.Contains(more, proto.Message(s.sum)) {
				if h.attendLocked(s.sum) {
					more = append(more, s.sum)
				}
			}
		}
	}
	return append(objs, more...)
}

// sweepAttentionLocked applies the rules to every session: time archives
// quiet ones.
func (h *Hub) sweepAttentionLocked() {
	var changed []proto.Message
	for _, s := range h.sessions {
		if h.attendLocked(s.sum) {
			changed = append(changed, s.sum)
		}
	}
	h.publishLocked(changed, nil)
}

func (h *Hub) sweepAttention() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sweepAttentionLocked()
}

// reattendLocked recomputes one session's attention and publishes it if
// it changed; for changes that do not go through its summary.
func (h *Hub) reattendLocked(skey string) {
	if s := h.sessions[skey]; s != nil && h.attendLocked(s.sum) {
		h.publishLocked([]proto.Message{s.sum}, nil)
	}
}

// --- pushes

// pushesTurnDone: a worker's turns are its leader's business, and a muted
// session, or one that is a card on its plugin's board (a platform with many
// sessions, docs/protocol.md §11.11), only pushes when it waits on the user.
func pushesTurnDone(s *pb.SessionSummary, onBoard bool) bool {
	switch {
	case paneUnverified(s), s.Attention == pb.Attention_ATTENTION_TEAM:
		return false
	case s.Muted || onBoard:
		return s.Attention == pb.Attention_ATTENTION_WAITING_ON_YOU
	}
	return true
}

// pushesCard: a card its leader handles is not the user's yet, nor one
// in a worker the team looks after.
func pushesCard(s *pb.SessionSummary, ix *pb.Interaction) bool {
	return !paneUnverified(s) && ix.GetHandledBy() == nil && s.GetAttention() != pb.Attention_ATTENTION_TEAM
}

// --- requests

func (h *Hub) setSessionMuted(m *pb.SetSessionMuted) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessions[sessionKey(m.GetSession())]
	if s == nil {
		return errNotFound("session")
	}
	if s.sum.Muted == m.GetMuted() {
		return nil
	}
	s.sum.Muted = m.GetMuted()
	h.publishLocked([]proto.Message{s.sum}, nil)
	return nil
}

func (h *Hub) archiveSession(m *pb.ArchiveSession) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	skey := sessionKey(m.GetSession())
	s := h.sessions[skey]
	if s == nil {
		return errNotFound("session")
	}
	now := h.now().UnixMilli()
	switch {
	case m.GetArchived() && s.sum.ArchivedAtMs == 0:
		s.sum.ArchivedAtMs = now
	case !m.GetArchived() && s.sum.ArchivedAtMs != 0:
		s.sum.ArchivedAtMs = 0
		h.keepLocked(skey, now)
	default:
		return nil
	}
	h.publishLocked([]proto.Message{s.sum}, nil)
	return nil
}

// --- briefs and turn digests

// applyReportedBrief takes a daemon's digest into the session's brief,
// unless the agent wrote one itself; a remote hub's brief is copied as it
// stands there.
func applyReportedBrief(sum *pb.SessionSummary, ds *pb.DaemonSession, link bool) {
	b := ds.GetDigestBrief()
	if b == nil {
		return
	}
	b = cleanBrief(b)
	if link {
		sum.Brief = b
		return
	}
	if sum.GetBrief().GetSource() == pb.BriefSource_BRIEF_SOURCE_AGENT {
		return
	}
	b.Source = pb.BriefSource_BRIEF_SOURCE_DIGEST
	sum.Brief = b
}

func cleanBrief(b *pb.Brief) *pb.Brief {
	c := proto.Clone(b).(*pb.Brief)
	c.Goal, c.Now = clipRunes(c.Goal, maxBriefLine), clipRunes(c.Now, maxBriefLine)
	c.Outcome, c.Ask = clipRunes(c.Outcome, maxBriefLong), clipRunes(c.Ask, maxBriefLong)
	if _, ok := pb.BriefKind_name[int32(c.Kind)]; !ok {
		c.Kind = pb.BriefKind_BRIEF_KIND_UNSPECIFIED
	}
	return c
}

// applyTurnDigestLocked puts a daemon's line for a turn on the turn that
// starts at seq: in the store, on the turn being folded if it is that one,
// and to the session's subscribers.
func (h *Hub) applyTurnDigestLocked(skey string, s *session, ds *pb.DaemonSession) {
	seq, line := ds.GetTurnDigestSeq(), clipRunes(ds.GetTurnDigest(), maxDigest)
	if seq == 0 || line == "" {
		return
	}
	a := h.attnLocked(skey)
	if a.digestSeq == seq && a.digest == line {
		return
	}
	var t *pb.Turn
	changed := true
	if s.fold != nil && s.fold.cur != nil && s.fold.cur.SeqFrom == seq {
		s.fold.cur.Digest = line
		s.fold.cur.Rev++
		t = proto.Clone(s.fold.cur).(*pb.Turn)
	} else {
		var err error
		if t, err = h.store.TurnFrom(skey, seq); err != nil {
			if !errors.Is(err, sql.ErrNoRows) {
				h.log.Warn("reading a turn failed", "session", skey, "err", err)
			}
			return // not here yet; the next report tries again
		}
		changed = t.Digest != line
		if changed {
			t.Digest = line
			t.Rev++
		}
	}
	if changed {
		if err := h.store.PutTurn(skey, t); err != nil {
			h.log.Warn("storing a turn digest failed", "session", skey, "err", err)
			return
		}
	}
	h.pluginTurnDigestLocked(skey, t)
	if err := h.recordTurnLedgerLocked(s.sum, t); err != nil {
		h.log.Error("writing turn to ledger failed", "err", err)
		return // leave the digest cache untouched so the daemon can retry
	}
	a.digestSeq, a.digest = seq, line
	if changed && len(s.subs) > 0 {
		s.pushLocked(&pb.Envelope{Body: &pb.Envelope_TurnUpdate{TurnUpdate: &pb.TurnUpdate{Session: splitKey(skey), Turns: []*pb.Turn{proto.Clone(t).(*pb.Turn)}}}})
	}
}

// TurnFrom reads the turn that starts at seq; sql.ErrNoRows if none.
func (s *Store) TurnFrom(skey string, seq uint64) (*pb.Turn, error) {
	var data []byte
	if err := s.db.QueryRow(`SELECT data FROM turns WHERE skey = ? AND seq_from = ? LIMIT 1`, skey, seq).Scan(&data); err != nil {
		return nil, err
	}
	t := &pb.Turn{}
	if err := proto.Unmarshal(data, t); err != nil {
		return nil, err
	}
	return t, nil
}

// PutTurn stores one turn as it is now.
func (s *Store) PutTurn(skey string, t *pb.Turn) error {
	data, err := proto.Marshal(t)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT OR REPLACE INTO turns (skey, turn_id, seq_from, data) VALUES (?, ?, ?, ?)`, skey, t.TurnId, t.SeqFrom, data)
	return err
}
