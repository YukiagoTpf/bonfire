package hub

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const fireKeeperRole = pb.SessionRole_SESSION_ROLE_FIRE_KEEPER

func (h *Hub) resumesFireKeeperLocked(m *pb.StartSession) bool {
	id := m.GetResumeAgentSessionId()
	if id == "" {
		return false
	}
	for _, session := range h.sessions {
		s := session.sum
		_, native, _ := strings.Cut(s.Ref.SessionId, ":")
		if s.Role == fireKeeperRole && s.Ref.MachineId == m.MachineId && s.Ref.EnvId == m.EnvId &&
			(s.Ref.SessionId == id || native == id) {
			return true
		}
	}
	return false
}

func (h *Hub) startFireKeeper(m *pb.StartSession) (*pb.SessionSummary, error) {
	if m.GetResumeAgentSessionId() != "" {
		return nil, invalidf("Fire Keeper starts as a new session")
	}
	h.mu.Lock()
	if h.ledger.fireStarting || swapBlocksStart(h.ledger.fireSwap) {
		h.mu.Unlock()
		return nil, protocol.Errorf("conflict", "Fire Keeper is already starting")
	}
	for _, s := range h.sessions {
		if s.sum.Role == fireKeeperRole && running(s.sum) && s.sum.ContinuedBy == "" {
			h.mu.Unlock()
			return nil, protocol.Errorf("conflict", "Fire Keeper already exists")
		}
	}
	d := h.daemons[m.GetMachineId()]
	env := h.envs[m.GetMachineId()+"/"+m.GetEnvId()]
	if d == nil || d.link != nil || env.GetHostKind() != runtimeHostKind {
		h.mu.Unlock()
		return nil, invalidf("Fire Keeper needs a local runtime environment")
	}
	wireRole := protocol.HasCap(d.caps, protocol.CapLedger)
	if !wireRole && m.GetCwd() == "" {
		h.mu.Unlock()
		return nil, invalidf("the current runtime needs a working directory for Fire Keeper")
	}
	h.ledger.fireStarting = true
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		h.ledger.fireStarting = false
		h.mu.Unlock()
	}()

	return h.launchFireKeeper(m, wireRole, nil)
}

func (h *Hub) launchFireKeeper(m *pb.StartSession, wireRole bool, swap *pb.FireKeeperSwapStatus) (*pb.SessionSummary, error) {
	// Fire Keeper is a hub-owned role. The current runtime can launch an
	// ordinary session before it learns the role and its memory directory.
	start := proto.CloneOf(m)
	if !wireRole {
		start.Role = pb.SessionRole_SESSION_ROLE_UNSPECIFIED
	}
	start.ParentPaneId, start.TaskTitle = "", ""
	start.ResumeAgentSessionId, start.Workspace = "", ""
	rep, err := h.forwardRuntime(m.MachineId, m.EnvId, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: start}}, startTimeout)
	if err != nil {
		return nil, err
	}
	got := rep.GetSessionSummary()
	if !validID(got.GetRef().GetSessionId()) {
		if swap != nil {
			return nil, errors.New("the machine did not say which Fire Keeper it started")
		}
		return nil, protocol.Errorf(protocol.CodeInternal, "the machine did not say which session it started")
	}
	ref := &pb.SessionRef{MachineId: m.MachineId, EnvId: m.EnvId, SessionId: got.Ref.SessionId}
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessions[sessionKey(ref)]
	if s == nil && swap != nil {
		// A runtime may resolve a provisional id before the launch reply arrives.
		if reported := h.reportedFireKeeperSwapLocked(swap); reported != nil {
			s = h.sessions[sessionKey(reported.Ref)]
		}
	}
	if s == nil {
		s = h.sessionLocked(ref)
		s.sum = proto.CloneOf(got)
		s.sum.Ref = ref
		s.teamStarted = h.now()
	}
	s.sum.Role, s.sum.Parent, s.sum.RepoKey, s.sum.ProjectId = fireKeeperRole, nil, "", ""
	if swap != nil {
		s.sum.FireKeeperReplaces = cloneRef(swap.GetRequest().GetPrevious())
		s.sum.FireKeeperReplacedAgent = swap.GetPreviousAgent()
	}
	s.sum.State = h.stateLocked(s.sum)
	if err := h.publishWithLocked([]proto.Message{s.sum}, nil, nil); err != nil {
		return nil, err
	}
	return proto.CloneOf(s.sum), nil
}

func hasProjectHandoff(s *pb.SessionSummary, project string) bool {
	for _, draft := range s.Handoffs {
		if draft.ProjectId == project {
			return true
		}
	}
	return false
}

func (h *Hub) storeHandoffLocked(keeper string, draft *pb.Handoff, entry *pb.LedgerEntry) error {
	var objects []proto.Message
	var summary *pb.SessionSummary
	s := h.sessions[keeper]
	if s != nil {
		summary = proto.CloneOf(s.sum)
		found := false
		for i, old := range summary.Handoffs {
			if old.Id == draft.Id {
				summary.Handoffs[i], found = proto.CloneOf(draft), true
				break
			}
		}
		if !found {
			summary.Handoffs = append([]*pb.Handoff{proto.CloneOf(draft)}, summary.Handoffs...)
			summary.Handoffs = summary.Handoffs[:min(len(summary.Handoffs), 20)]
		}
		objects = append(objects, summary)
	}
	var inserted bool
	write := func(tx *sql.Tx) error {
		data, err := proto.Marshal(draft)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO ledger_handoffs (id, session_id, project_id, state, data) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET state=excluded.state, data=excluded.data`, draft.Id, keeper, draft.ProjectId, draft.State, data); err != nil {
			return err
		}
		if entry != nil {
			inserted, err = insertLedgerEntry(tx, entry, "handoff:"+draft.Id)
		}
		return err
	}
	if len(objects) != 0 {
		if err := h.publishWithLocked(objects, nil, write); err != nil {
			return err
		}
		s.sum = summary
	} else {
		tx, err := h.store.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := write(tx); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	if inserted {
		h.pushLedgerLocked(&pb.LedgerUpdate{ProjectId: entry.ProjectId, Entries: []*pb.LedgerEntry{entry}})
	}
	return nil
}

func (h *Hub) handoffLocked(id string) (string, *pb.Handoff, error) {
	if len(id) > 128 || !validID(id) {
		return "", nil, invalidf("invalid handoff id")
	}
	var keeper, project string
	var data []byte
	err := h.store.db.QueryRow("SELECT session_id, project_id, data FROM ledger_handoffs WHERE id=?", id).Scan(&keeper, &project, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, errNotFound("handoff")
	}
	if err != nil {
		return "", nil, err
	}
	draft := &pb.Handoff{}
	if err := proto.Unmarshal(data, draft); err != nil {
		return "", nil, err
	}
	draft.ProjectId = project
	return keeper, draft, nil
}

func (h *Hub) recoverHandoffsLocked() error {
	for {
		rows, err := h.store.db.Query("SELECT id FROM ledger_handoffs WHERE state=? LIMIT 100", pb.HandoffState_HANDOFF_STATE_SENDING)
		if err != nil {
			return err
		}
		var ids []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		err = rows.Err()
		rows.Close()
		if err != nil || len(ids) == 0 {
			return err
		}
		for _, id := range ids {
			keeper, draft, err := h.handoffLocked(id)
			if err != nil {
				return err
			}
			draft.State = pb.HandoffState_HANDOFF_STATE_FAILED
			draft.Error = "delivery is uncertain after a restart; check the conversation"
			if err := h.storeHandoffLocked(keeper, draft, nil); err != nil {
				return err
			}
		}
	}
}

func (h *Hub) draftHandoffLocked(s *pb.SessionSummary, m *pb.DraftHandoff) (*pb.Handoff, error) {
	if s.Role != fireKeeperRole {
		return nil, forbiddenf("only Fire Keeper may draft a handoff")
	}
	p, err := h.projectByNameLocked(m.GetProject())
	if err != nil {
		return nil, err
	}
	text := strings.TrimSpace(m.GetText())
	if text == "" || !boundedText(text, 4000) {
		return nil, invalidf("handoff must be 1 to 4000 characters")
	}
	if len(s.Handoffs) != 0 {
		latest := s.Handoffs[0]
		if latest.State == pb.HandoffState_HANDOFF_STATE_DRAFT && latest.ProjectId == p.Id && latest.Text == text {
			return proto.CloneOf(latest), nil
		}
	}
	draft := &pb.Handoff{Id: ledgerID(), ProjectId: p.Id, Text: text, State: pb.HandoffState_HANDOFF_STATE_DRAFT, CreatedAtMs: h.now().UnixMilli()}
	return draft, h.storeHandoffLocked(sessionKey(s.Ref), draft, nil)
}

func (h *Hub) confirmHandoff(id string) (*pb.Handoff, error) {
	h.mu.Lock()
	keeper, draft, err := h.handoffLocked(id)
	if err == nil {
		_, err = h.projectLocked(draft.ProjectId)
	}
	if err != nil {
		h.mu.Unlock()
		return nil, err
	}
	if draft.State != pb.HandoffState_HANDOFF_STATE_DRAFT {
		h.mu.Unlock()
		return draft, nil
	}
	if s := h.sessions[keeper]; s != nil && s.sum.Role == fireKeeperRole && !running(s.sum) {
		h.mu.Unlock()
		return nil, forbiddenf("the previous Fire Keeper is read-only")
	}
	draft.State = pb.HandoffState_HANDOFF_STATE_SENDING
	entry := h.entry(draft.ProjectId, pb.LedgerSource_LEDGER_SOURCE_USER, ledgerText(draft.Text), id)
	err = h.storeHandoffLocked(keeper, draft, entry)
	h.mu.Unlock()
	if err != nil {
		return nil, err
	}

	h.ledger.keeperRoute.Lock()
	defer h.ledger.keeperRoute.Unlock()
	ref, sendErr := h.sendProjectHandoff(id)

	h.mu.Lock()
	defer h.mu.Unlock()
	_, draft, err = h.handoffLocked(id)
	if err != nil {
		return nil, err
	}
	draft.State, draft.Smith = pb.HandoffState_HANDOFF_STATE_SENT, ref
	if sendErr != nil {
		draft.State, draft.Error = pb.HandoffState_HANDOFF_STATE_FAILED, ledgerText(sendErr.Error())
	}
	return draft, h.storeHandoffLocked(keeper, draft, nil)
}

func (h *Hub) sendProjectHandoff(id string) (*pb.SessionRef, error) {
	h.mu.Lock()
	_, d, err := h.handoffLocked(id)
	if err != nil {
		h.mu.Unlock()
		return nil, err
	}
	text := "来自 Fire Keeper（用户确认过）：" + d.Text
	p, err := h.projectLocked(d.GetProjectId())
	if err != nil {
		h.mu.Unlock()
		return nil, err
	}
	// A keeper that is already running hears it, wherever it runs on the
	// project's filesystem.
	var ref *pb.SessionRef
	for _, loc := range p.Locations {
		if ref, _ = h.keeperTargetLocked(p, loc); ref != nil {
			break
		}
	}
	var start *pb.StartSession
	if ref == nil {
		var location *pb.ProjectLocation
		var noRuntime bool
		for _, loc := range p.Locations {
			daemon := h.daemons[loc.MachineId]
			if daemon == nil || daemon.link != nil {
				continue
			}
			// A keeper starts in the runtime environment beside the
			// project's filesystem, so that is the one that has to be up.
			rt := h.runtimeEnvLocked(loc.MachineId, h.filesEnvLocked(loc.MachineId, loc.EnvId))
			if rt == "" {
				noRuntime = true
				continue
			}
			if h.envOnlineLocked(loc.MachineId, rt) {
				location = loc
				break
			}
		}
		if location == nil {
			h.mu.Unlock()
			if noRuntime {
				return nil, errNoRuntime()
			}
			return nil, errNotFound("an online directory for the project")
		}
		_, start = h.keeperTargetLocked(p, location)
	}
	if ref != nil {
		h.mu.Unlock()
		result, err := h.sendMessage(&pb.SendMessage{Session: ref, Text: text, ClientMsgId: "handoff:" + d.Id})
		if err != nil {
			return ref, err
		}
		if result.GetDelivery() != pb.Delivery_DELIVERY_YES {
			return ref, fmt.Errorf("delivery is uncertain; check the conversation")
		}
		h.answeredEscalation(sessionKey(ref))
		return ref, nil
	}
	start.Prompt = text
	h.mu.Unlock()
	s, err := h.startTeamSession(start, nil)
	if err != nil {
		return nil, fmt.Errorf("could not start Keeper; check the workspace before confirming another draft: %w", err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return cloneRef(s.sum.Ref), nil
}
