package hub

import (
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func (h *Hub) askKeeper(m *pb.AskKeeper) (*pb.KeeperReply, error) {
	return h.commandKeeper("keeper", m)
}

// Handoffs and first questions share a project's launch guard. A slow
// Keeper on one machine must not serialize requests to every other project.
func (h *Hub) lockKeeperRoute(project string) func() {
	h.mu.Lock()
	guard := h.ledger.keeperRoutes[project]
	if guard == nil {
		guard = &keeperRoute{}
		h.ledger.keeperRoutes[project] = guard
	}
	guard.users++
	h.mu.Unlock()
	guard.Lock()
	return func() {
		guard.Unlock()
		h.mu.Lock()
		defer h.mu.Unlock()
		guard.users--
		if guard.users == 0 {
			delete(h.ledger.keeperRoutes, project)
		}
	}
}

func (h *Hub) commandKeeper(owner string, m *pb.AskKeeper) (*pb.KeeperReply, error) {
	h.mu.Lock()
	project, _, _ := h.askedProjectLocked(m)
	projectID := project.GetId()
	h.mu.Unlock()
	defer h.lockKeeperRoute(projectID)()
	rep, err := h.executeCommand("keeper", owner, m.RequestId, func(t *transition) error {
		if m.ProjectId == "" && strings.TrimSpace(m.Project) == "" && m.Cwd == "" {
			return invalidf("missing project")
		}
		if strings.TrimSpace(m.Text) == "" && len(m.Attachments) == 0 {
			return invalidf("nothing to say")
		}
		p, loc, err := h.askedProjectLocked(m)
		if err != nil {
			return err
		}
		ref, start := h.keeperTargetLocked(p, loc)
		if ref != nil {
			return h.queueMessageLocked(t, &pb.SendMessage{Session: ref, Text: m.Text, Attachments: m.Attachments}, effectPlan{Answer: true})
		}
		// A recovered launch can still be awaiting its daemon's reply.
		if h.outbox.keeperStarts[p.Id] {
			return protocol.Errorf("busy", "the project Keeper is already starting")
		}
		start.Prompt, start.Attachments = m.Text, m.Attachments
		if err := h.routeStartLocked(start); err != nil {
			return err
		}
		if h.movingKeeperLocked(start) {
			return protocol.Errorf("conflict", "the project Keeper is moving to headless")
		}
		if err := h.queueStartLocked(t, start, effectPlan{Project: p.Id}); err != nil {
			return err
		}
		t.after = func() { h.outbox.keeperStarts[p.Id] = true }
		return nil
	})
	return rep.GetKeeperReply(), err
}

func (t *transition) keeper(s *session, started bool) {
	reply := &pb.KeeperReply{Started: started}
	if s != nil {
		reply.Keeper = s.sum
	}
	t.reply = &pb.Envelope{Body: &pb.Envelope_KeeperReply{KeeperReply: reply}}
}
