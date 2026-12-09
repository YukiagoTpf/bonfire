package hub

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const (
	stalledTrouble     = pb.SessionTroubleKind_SESSION_TROUBLE_KIND_STALLED
	interruptedTrouble = pb.SessionTroubleKind_SESSION_TROUBLE_KIND_INTERRUPTED
	interruptWindow    = 10 * time.Second
)

// Input-box notifications and TeamWait each report an incident once.
type troubleNotice struct {
	kind   pb.SessionTroubleKind
	since  int64
	parent string
}

type troubleHistory struct {
	told, waited troubleNotice
	stall        *stallActions
}

func userTrouble(s *pb.SessionSummary) bool {
	tr := s.GetTrouble()
	if tr.GetParentTold() {
		return false
	}
	switch tr.GetKind() {
	case interruptedTrouble:
		return true
	case stalledTrouble:
		return s.Role != pb.SessionRole_SESSION_ROLE_KEEPER || tr.Step >= 2
	}
	return false
}

// Inspect the last live state before replacing it with NOT_RUNNING. A
// transport disconnect alone says nothing about the agent's current turn.
func (h *Hub) interruptedLocked(s *session) bool {
	sum := s.sum
	if !running(sum) || (sum.Role == pb.SessionRole_SESSION_ROLE_LEADER && sum.DoneAtMs != 0) {
		return false
	}
	if sum.HostStatus == pb.HostStatus_HOST_STATUS_WORKING || sum.HostStatus == pb.HostStatus_HOST_STATUS_BLOCKED ||
		sum.TurnStartedAtMs != 0 || sum.PendingInteractions != 0 {
		return true
	}
	if s.fold != nil {
		return s.hasOpenTurn()
	}
	// A restored session may have a turn whose first item had no timestamp.
	turns, err := h.store.Turns(sessionKey(sum.Ref), 0, 1)
	if err != nil {
		h.log.Error("checking interrupted turn failed", "err", err)
		return true // a failed read cannot confirm a clean exit
	}
	return len(turns) != 0 && turns[0].State == pb.TurnState_TURN_STATE_RUNNING
}

func (s *session) markInterrupted(at time.Time) {
	s.sum.Trouble = &pb.SessionTrouble{Kind: interruptedTrouble, SinceMs: at.UnixMilli(),
		ParentTold: s.sum.Role == pb.SessionRole_SESSION_ROLE_WORKER}
}

// Run after applying the whole report and its team hints: a child can
// precede its parent in the list, or its parent can vanish in this report.
func (h *Hub) reportStallLocked(s *session, ds *pb.DaemonSession, at time.Time) bool {
	sum, old := s.sum, s.sum.Trouble
	if sum.HostStatus != pb.HostStatus_HOST_STATUS_WORKING || ds.StalledSinceMs <= 0 || ds.StallStep == 0 {
		if old != nil && (old.Kind == stalledTrouble || running(sum)) {
			sum.Trouble = nil
			return true
		}
		return false
	}
	actions := h.stallActionsLocked(s, ds.StalledSinceMs)
	if actions != nil && actions.Dismissed {
		sum.Trouble = nil
		return old != nil
	}
	tr := &pb.SessionTrouble{Kind: stalledTrouble, SinceMs: ds.StalledSinceMs, Step: ds.StallStep}
	if actions != nil {
		tr.NudgedAtMs = actions.NudgedAt
	}
	if tr.Step == 1 {
		switch sum.Role {
		case pb.SessionRole_SESSION_ROLE_LEADER, pb.SessionRole_SESSION_ROLE_WORKER:
			tr.ParentTold = !sum.UserDriven && h.liveTroubleParentLocked(sum.Parent) != nil
		case pb.SessionRole_SESSION_ROLE_KEEPER:
			if actions != nil && !actions.Attempted && tr.SinceMs >= at.Add(-troubleRetention).UnixMilli() &&
				sum.PendingInteractions == 0 && sum.State == pb.SessionState_SESSION_STATE_WORKING {
				next := *actions
				next.Attempted = true
				if err := h.saveStallActionsLocked(s, next); err != nil {
					h.log.Error("reserving keeper nudge failed", "err", err)
				} else {
					go h.nudgeKeeper(cloneRef(sum.Ref), tr.SinceMs, stallMinutes(tr, at))
				}
			}
		}
	}
	if proto.Equal(old, tr) {
		return false
	}
	sum.Trouble = tr
	return true
}

func stallMinutes(tr *pb.SessionTrouble, now time.Time) int64 {
	return max(0, int64(now.Sub(time.UnixMilli(tr.SinceMs))/time.Minute))
}

func troubleLine(s *pb.SessionSummary, now time.Time) string {
	if s.Trouble.Kind == interruptedTrouble {
		return memberName(s) + " 在工作中中断了"
	}
	return fmt.Sprintf("%s %d 分钟没有进展", memberName(s), stallMinutes(s.Trouble, now))
}

func (h *Hub) liveTroubleParentLocked(ref *pb.SessionRef) *session {
	if !h.envOnlineLocked(ref.GetMachineId(), ref.GetEnvId()) {
		return nil
	}
	return h.liveLocked(ref)
}

func noticeFor(s *pb.SessionSummary) troubleNotice {
	return troubleNotice{s.Trouble.Kind, s.Trouble.SinceMs, sessionKey(s.Parent)}
}

func (h *Hub) tellTroubledChildrenLocked(keys []string) {
	for _, k := range keys {
		s := h.sessions[k]
		if s == nil || !s.sum.Trouble.GetParentTold() {
			continue
		}
		h.tellTroubleIfIdleLocked(s)
	}
}

func (h *Hub) tellTroubleIfIdleLocked(s *session) {
	notice := noticeFor(s.sum)
	if s.trouble.told == notice {
		return
	}
	parent := h.liveTroubleParentLocked(s.sum.Parent)
	if parent == nil || !canSwapHandoff(parent.sum) {
		return
	}
	s.trouble.told = notice
	go h.tellTrouble(s, notice)
}

// Recheck after taking the parent's typing lock. The report that made it
// idle may already have been followed by a card or a new turn.
func (h *Hub) tellTrouble(child *session, notice troubleNotice) {
	lock := h.sendLock(notice.parent)
	if lock == nil {
		return
	}
	lock.Lock()
	defer lock.Unlock()
	h.mu.Lock()
	if h.sessions[sessionKey(child.sum.Ref)] != child || !child.sum.Trouble.GetParentTold() || noticeFor(child.sum) != notice {
		h.mu.Unlock()
		return
	}
	parent := h.liveTroubleParentLocked(child.sum.Parent)
	if parent == nil || !canSwapHandoff(parent.sum) {
		child.trouble.told = troubleNotice{}
		h.mu.Unlock()
		return
	}
	mark := fmt.Sprintf("trouble_parent:%s/%d/%d/%s", sessionKey(child.sum.Ref), notice.kind, notice.since, notice.parent)
	if !h.claimTroubleNotice(mark, notice.since) {
		h.mu.Unlock()
		return
	}
	ref, line := cloneRef(parent.sum.Ref), troubleLine(child.sum, h.now())
	d := h.daemons[ref.MachineId]
	h.noteSaidLocked(notice.parent, line)
	h.mu.Unlock()
	if _, err := h.sendUnderLock(&pb.SendMessage{Session: ref, Text: line, Delivery: "now_if_idle", ClientMsgId: ledgerID()}, false, d); err != nil {
		h.log.Info("telling parent about session trouble failed", "err", err)
	}
}

// Reserve the notification before sending it: replaying a report after
// a hub restart must not type twice into a parent or alert a phone twice.
func (h *Hub) claimTroubleNotice(key string, since int64) bool {
	if since < h.now().Add(-troubleRetention).UnixMilli() {
		return false // a replay may already have outlived its delivery mark
	}
	result, err := h.store.db.Exec("INSERT OR IGNORE INTO meta(key,value) VALUES(?, ?)", key, since)
	if err == nil {
		var n int64
		n, err = result.RowsAffected()
		if err == nil {
			return n == 1
		}
	}
	h.log.Error("recording trouble notification failed", "err", err)
	return false
}

// One persisted window per environment keeps its identity and membership
// across a hub restart, even if an earlier member already resumed.
type interruptBatch struct {
	StartMs int64
	ID      string
	Members map[string]bool
}

func (h *Hub) batchInterruptionsLocked(env string, keys []string, at time.Time) ([]proto.Message, func(*sql.Tx) error) {
	var added []*pb.SessionSummary
	for _, k := range keys {
		s := h.sessions[k]
		if s != nil && s.sum.Trouble.GetKind() == interruptedTrouble && s.sum.Trouble.BatchId == "" {
			added = append(added, s.sum)
		}
	}
	if len(added) == 0 {
		return nil, nil
	}
	key := "interrupt_batch:" + env
	var b interruptBatch
	data, err := h.store.Meta(key)
	if err == nil && data != "" {
		err = json.Unmarshal([]byte(data), &b)
	}
	if err != nil {
		h.log.Error("reading interruption batch failed", "err", err)
	}
	age := at.Sub(time.UnixMilli(b.StartMs))
	if err != nil || b.Members == nil || age < 0 || age >= interruptWindow {
		b = interruptBatch{StartMs: at.UnixMilli(), ID: ledgerID(), Members: make(map[string]bool, len(added))}
	}
	for _, s := range added {
		b.Members[s.Ref.SessionId] = true
		s.Trouble.BatchId = b.ID
	}
	var changed []proto.Message
	for _, k := range keys {
		s := h.sessions[k]
		if s == nil {
			continue
		}
		tr := s.sum.Trouble
		if tr.GetKind() == interruptedTrouble && tr.BatchId == b.ID && tr.BatchSize != uint32(len(b.Members)) {
			tr.BatchSize = uint32(len(b.Members))
			changed = append(changed, s.sum)
		}
	}
	return changed, func(tx *sql.Tx) error {
		data, err := json.Marshal(b)
		if err == nil {
			_, err = tx.Exec("INSERT OR REPLACE INTO meta(key,value) VALUES(?,?)", key, string(data))
		}
		return err
	}
}
