package hub

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"time"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const (
	stalledTrouble     = pb.SessionTroubleKind_SESSION_TROUBLE_KIND_STALLED
	interruptedTrouble = pb.SessionTroubleKind_SESSION_TROUBLE_KIND_INTERRUPTED
	interruptWindow    = 10 * time.Second
	// A pane exit can reach the hub just before herdr stops. Only fold in
	// recent exits, well before their individual push timers can fire.
	restartLookback = 5 * time.Second
)

// Input-box notifications and TeamWait each report an incident once.
type troubleNotice struct {
	kind   pb.SessionTroubleKind
	since  int64
	parent string
}

type troubleHistory struct {
	told  troubleNotice
	stall *stallActions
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
func (h *Hub) interruptedLocked(s *session, batch *interruptBatch, at time.Time) bool {
	sum := s.sum
	status := sum.HostStatus
	if s.preDiscoveryStatus != pb.HostStatus_HOST_STATUS_UNSPECIFIED && !s.discoveryExpired(at) && batch.includesCandidate(sum.Ref.SessionId, at) {
		status = s.preDiscoveryStatus
	}
	if !running(sum) || s.defaultCodexPaneAttribution && status == pb.HostStatus_HOST_STATUS_PANE_UNVERIFIED ||
		(sum.Role == pb.SessionRole_SESSION_ROLE_LEADER && sum.DoneAtMs != 0) {
		return false
	}
	if status == pb.HostStatus_HOST_STATUS_WORKING || status == pb.HostStatus_HOST_STATUS_BLOCKED ||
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
			tr.ParentTold = !userDrivenLeader(sum) && h.liveTroubleParentLocked(sum.Parent) != nil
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
	if s.sum.Role == pb.SessionRole_SESSION_ROLE_WORKER && s.sum.Trouble.GetKind() == interruptedTrouble {
		return
	} // committed with its fleet change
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
	StartMs    int64
	Instance   string
	ID         string
	Candidates map[string]bool
	Members    map[string]bool
}

func (d *daemonConn) keepHerdrBatch(env string, b interruptBatch) {
	if d.herdrBatches == nil {
		d.herdrBatches = make(map[string]interruptBatch)
	}
	d.herdrBatches[env] = b
}

func (h *Hub) loadHerdrBatchLocked(env string) (interruptBatch, bool) {
	var b interruptBatch
	data, err := h.store.Meta("interrupt_batch:" + env)
	if err == nil && data != "" {
		err = json.Unmarshal([]byte(data), &b)
	}
	if err != nil {
		h.log.Error("reading interruption batch failed", "err", err)
		return interruptBatch{}, false
	}
	if b.Instance == "" {
		// The last known instance remains useful after the old batch is pruned.
		b.Instance, err = h.store.Meta("herdr_instance:" + env)
		if err != nil {
			h.log.Error("reading herdr instance failed", "err", err)
			return interruptBatch{}, false
		}
	}
	return b, true
}

// Read the instance from the same report as the recovered sessions. The
// first known instance establishes a baseline, even if the fleet is empty.
func (h *Hub) herdrBatchLocked(d *daemonConn, env, instance string, at time.Time) (interruptBatch, bool, []string) {
	if !validID(instance) {
		return interruptBatch{}, false, nil
	}
	b, ok := d.herdrBatches[env]
	if !ok {
		b, ok = h.loadHerdrBatchLocked(env)
		if !ok {
			return interruptBatch{}, false, nil
		}
		d.keepHerdrBatch(env, b)
	}
	if b.Instance == instance {
		return b, false, nil
	}
	previous := b.Instance
	b = interruptBatch{StartMs: at.UnixMilli(), Instance: instance}
	if previous == "" {
		return b, true, nil
	}
	b.ID = ledgerID()
	b.Members, b.Candidates = make(map[string]bool), make(map[string]bool)
	var recent []string
	for _, key := range h.sessionsOfLocked(env + "/") {
		s := h.sessions[key]
		sum := s.sum
		switch {
		case running(sum) && (!s.defaultCodexPaneAttribution || sum.HostStatus != pb.HostStatus_HOST_STATUS_PANE_UNVERIFIED ||
			s.preDiscoveryStatus != pb.HostStatus_HOST_STATUS_UNSPECIFIED):
			b.Candidates[sum.Ref.SessionId] = true
		case sum.Trouble.GetKind() == interruptedTrouble && sum.Trouble.BatchId == "":
			age := at.Sub(time.UnixMilli(sum.Trouble.SinceMs))
			if age >= 0 && age < restartLookback {
				b.Candidates[sum.Ref.SessionId] = true
				recent = append(recent, key)
			}
		}
	}
	return b, true, recent
}

func (b *interruptBatch) includesCandidate(id string, at time.Time) bool {
	age := at.Sub(time.UnixMilli(b.StartMs))
	return b.ID != "" && b.Members != nil && age >= 0 && age < interruptWindow && b.Candidates[id]
}

func (h *Hub) batchInterruptionsLocked(b *interruptBatch, keys, interrupted []string, at time.Time) []proto.Message {
	if len(interrupted) == 0 || b.ID == "" {
		return nil
	}
	assigned := false
	for _, k := range interrupted {
		s := h.sessions[k]
		if s != nil && s.sum.Trouble.GetKind() == interruptedTrouble && b.includesCandidate(s.sum.Ref.SessionId, at) {
			if !assigned {
				// The connection caches the committed batch.
				b.Members = maps.Clone(b.Members)
			}
			b.Members[s.sum.Ref.SessionId] = true
			s.sum.Trouble.BatchId = b.ID
			assigned = true
		}
	}
	if !assigned {
		return nil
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
	return changed
}

func (b interruptBatch) save(tx *sql.Tx, env string) error {
	data, err := json.Marshal(b)
	if err != nil {
		return err
	}
	if _, err := tx.Exec("INSERT OR REPLACE INTO meta(key,value) VALUES(?,?)", "interrupt_batch:"+env, string(data)); err != nil {
		return err
	}
	_, err = tx.Exec("INSERT OR REPLACE INTO meta(key,value) VALUES(?,?)", "herdr_instance:"+env, b.Instance)
	return err
}
