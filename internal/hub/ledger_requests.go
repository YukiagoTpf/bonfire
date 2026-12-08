package hub

import (
	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func (c *clientConn) ledgerRequest(req *pb.Envelope) (*pb.Envelope, error) {
	if !c.supportsLedger() {
		return nil, ledgerUnsupported()
	}
	h := c.hub
	if m := req.GetConfirmHandoff(); m != nil {
		if c.dev.Role != pb.DeviceRole_DEVICE_ROLE_OWNER {
			return nil, forbiddenf("only an owner may confirm handoffs")
		}
		d, err := h.confirmHandoff(m.HandoffId)
		return wrap(&pb.Envelope{Body: &pb.Envelope_Handoff{Handoff: d}}, err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	switch b := req.Body.(type) {
	case *pb.Envelope_LedgerPage:
		p, err := h.ledgerPageLocked(b.LedgerPage)
		return wrap(&pb.Envelope{Body: &pb.Envelope_LedgerPageReply{LedgerPageReply: p}}, err)
	case *pb.Envelope_LedgerNotes:
		n, err := h.ledgerNotesLocked(b.LedgerNotes.GetProjectId())
		return wrap(&pb.Envelope{Body: &pb.Envelope_LedgerNotesReply{LedgerNotesReply: n}}, err)
	case *pb.Envelope_AddLedgerEntry:
		if !canAnswer(c.dev.Role) {
			return nil, forbiddenf("this device may not write to the ledger")
		}
		e, err := h.addLedgerLocked(b.AddLedgerEntry.GetProjectId(), b.AddLedgerEntry.GetText(), nil)
		return wrap(&pb.Envelope{Body: &pb.Envelope_LedgerEntry{LedgerEntry: e}}, err)
	case *pb.Envelope_SaveLedgerNote:
		if !canAnswer(c.dev.Role) {
			return nil, forbiddenf("this device may not write notes")
		}
		n, err := h.saveLedgerNoteLocked(b.SaveLedgerNote.GetProjectId(), b.SaveLedgerNote.GetNote(), c.dev.ID, true)
		return wrap(&pb.Envelope{Body: &pb.Envelope_LedgerNote{LedgerNote: n}}, err)
	case *pb.Envelope_RenameProject:
		if c.dev.Role != pb.DeviceRole_DEVICE_ROLE_OWNER {
			return nil, forbiddenf("only an owner may rename projects")
		}
		p, err := h.renameProjectLocked(b.RenameProject)
		return wrap(&pb.Envelope{Body: &pb.Envelope_Project{Project: p}}, err)
	case *pb.Envelope_MergeProjects:
		if c.dev.Role != pb.DeviceRole_DEVICE_ROLE_OWNER {
			return nil, forbiddenf("only an owner may merge projects")
		}
		p, err := h.mergeProjectsLocked(b.MergeProjects)
		return wrap(&pb.Envelope{Body: &pb.Envelope_Project{Project: p}}, err)
	}
	return nil, protocol.Errorf(protocol.CodeUnsupported, "unknown ledger request")
}

func (h *Hub) agentProjectLocked(s *pb.SessionSummary, requested string) (string, error) {
	if s.Role == fireKeeperRole {
		p, err := h.projectByNameLocked(requested)
		return p.GetId(), err
	}
	if s.ProjectId == "" {
		return "", errNotFound("a project for this session")
	}
	if requested != "" && requested != s.ProjectId {
		requested = h.projectIDLocked(requested)
	}
	if requested != "" && requested != s.ProjectId {
		if len(requested) <= 128 && h.ledger.archived.projects[requested] != nil {
			return "", errNotFound("project")
		}
		return "", forbiddenf("you may only use your own project's ledger")
	}
	return s.ProjectId, nil
}

func (h *Hub) agentLedger(caller string, m *pb.AgentLedgerRequest) (*pb.TeamReply, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	session := h.sessions[caller]
	if session == nil {
		return nil, errNotFound("this session on the hub")
	}
	s := session.sum
	if !running(s) || s.ContinuedBy != "" {
		return nil, forbiddenf("this session has ended")
	}
	reply := &pb.AgentLedgerReply{}
	switch op := m.GetOperation().(type) {
	case *pb.AgentLedgerRequest_Fleet:
		if s.Role != fireKeeperRole {
			return nil, forbiddenf("only Fire Keeper may read the local fleet as an agent")
		}
		return &pb.TeamReply{LedgerFleet: h.agentFleetLocked()}, nil
	case *pb.AgentLedgerRequest_Page:
		id, err := h.agentProjectLocked(s, op.Page.GetProjectId())
		if err != nil {
			return nil, err
		}
		page, err := h.ledgerPageLocked(&pb.LedgerPage{ProjectId: id, BeforeId: op.Page.GetBeforeId(), SinceId: op.Page.GetSinceId(), Limit: op.Page.GetLimit()})
		if err != nil {
			return nil, err
		}
		reply.Result = &pb.AgentLedgerReply_Page{Page: page}
	case *pb.AgentLedgerRequest_Notes:
		id, err := h.agentProjectLocked(s, op.Notes.GetProjectId())
		if err != nil {
			return nil, err
		}
		notes, err := h.ledgerNotesLocked(id)
		if err != nil {
			return nil, err
		}
		reply.Result = &pb.AgentLedgerReply_Notes{Notes: notes}
	case *pb.AgentLedgerRequest_Add:
		if s.Role == fireKeeperRole {
			return nil, forbiddenf("Fire Keeper may only read and draft handoffs")
		}
		id, err := h.agentProjectLocked(s, op.Add.GetProjectId())
		if err != nil {
			return nil, err
		}
		entry, err := h.addLedgerLocked(id, op.Add.GetText(), s)
		if err != nil {
			return nil, err
		}
		reply.Result = &pb.AgentLedgerReply_Entry{Entry: entry}
	case *pb.AgentLedgerRequest_Save:
		if s.Role != pb.SessionRole_SESSION_ROLE_KEEPER || op.Save.GetNote().GetDeleted() {
			return nil, forbiddenf("only Keeper may write notes; deletion is a user action")
		}
		id, err := h.agentProjectLocked(s, op.Save.GetProjectId())
		if err != nil {
			return nil, err
		}
		note, err := h.saveLedgerNoteLocked(id, op.Save.GetNote(), caller, false)
		if err != nil {
			return nil, err
		}
		reply.Result = &pb.AgentLedgerReply_Note{Note: note}
	case *pb.AgentLedgerRequest_Task:
		task, err := h.editTaskLocked(s, op.Task)
		if err != nil {
			return nil, err
		}
		reply.Result = &pb.AgentLedgerReply_Task{Task: task}
	case *pb.AgentLedgerRequest_Draft:
		draft, err := h.draftHandoffLocked(s, op.Draft)
		if err != nil {
			return nil, err
		}
		reply.Result = &pb.AgentLedgerReply_Handoff{Handoff: draft}
	default:
		return nil, invalidf("missing ledger command")
	}
	return &pb.TeamReply{Ledger: reply}, nil
}

func (h *Hub) agentFleetLocked() *pb.FleetUpdate {
	fleet := &pb.FleetUpdate{Full: true, Rev: h.rev}
	for _, m := range h.machines {
		if m.HubId == "" {
			fleet.Machines = append(fleet.Machines, m)
		}
	}
	for _, e := range h.envs {
		if m := h.machines[e.MachineId]; m != nil && m.HubId == "" {
			fleet.Envs = append(fleet.Envs, e)
		}
	}
	for _, s := range h.sessions {
		if m := h.machines[s.sum.Ref.MachineId]; m != nil && m.HubId == "" {
			fleet.Sessions = append(fleet.Sessions, s.sum)
		}
	}
	for _, p := range h.ledger.projects {
		fleet.Projects = append(fleet.Projects, p)
	}
	for _, t := range h.ledger.tasks {
		h.ledger.appendFleetTask(fleet, t)
	}
	return proto.CloneOf(fleet)
}
