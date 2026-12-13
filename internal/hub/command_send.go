package hub

import (
	"fmt"
	"strings"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"google.golang.org/protobuf/proto"
)

func (h *Hub) commandMessage(m *pb.SendMessage, answer bool) (*pb.SendResult, error) {
	rep, err := h.executeCommand("message", sessionKey(m.GetSession()), m.GetClientMsgId(), func(t *transition) error {
		return h.queueMessageLocked(t, proto.CloneOf(m), effectPlan{Answer: answer})
	})
	return rep.GetSendResult(), err
}

func (h *Hub) queueMessageLocked(t *transition, m *pb.SendMessage, p effectPlan) error {
	if _, err := h.sendTargetLocked(m, false, nil); err != nil {
		return err
	}
	m.EffectId = ""
	t.enqueue(sessionKey(m.Session), "send", &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: m}}, p)
	return nil
}

func (h *Hub) commandTeamSend(caller, id string, op *pb.TeamSend) (*pb.TeamReply, error) {
	rep, err := h.executeCommand("send", caller, id, func(t *transition) error {
		if strings.TrimSpace(op.Text) == "" {
			return invalidf("nothing to send")
		}
		s, err := h.findControlledMemberLocked(caller, op.Session)
		if err != nil {
			return err
		}
		return h.queueMessageLocked(t, &pb.SendMessage{Session: cloneRef(s.sum.Ref), Text: op.Text}, effectPlan{Team: true, Caller: caller, Answer: true})
	})
	return rep.GetTeamReply(), err
}

func (h *Hub) finishSendLocked(t *transition, e *effect, rep *pb.Envelope) {
	s := h.sessions[e.Key]
	p := e.plan
	if p.First {
		// A failed first prompt does not undo the successful Worker launch.
		if t.failure != nil {
			h.log.Warn("initial prompt failed", "session", e.Key, "err", t.failure)
			t.failure = nil
		}
		if t.Kind == "start" {
			if s == nil {
				t.failure = errNotFound("started Worker")
				return
			}
			t.reply = sessionStartReply(s.sum)
			return
		}
		t.teamReply(h.spawnReplyLocked(s, e.req.GetSendMessage().Session, p.Message))
		return
	}
	if t.failure != nil {
		return
	}
	if p.Answer && rep.GetSendResult().GetDelivery() == pb.Delivery_DELIVERY_YES && s != nil && s.sum.Escalation != nil && s.sum.Escalation.InteractionId == "" {
		old := proto.CloneOf(s.sum)
		t.undo = func() { s.sum = old }
		s.sum.Escalation = nil
		t.objects = []proto.Message{s.sum}
	}
	switch t.Kind {
	case "send":
		member := &pb.TeamReply{Message: fmt.Sprintf("sent to %s", e.req.GetSendMessage().Session.SessionId)}
		if s != nil {
			mem := h.memberLocked(s)
			member.Members = []*pb.TeamMember{mem}
			member.Message = "sent to " + mem.Title
		}
		t.teamReply(member)
		t.after = func() { h.dropRelayLocked(p.Caller, e.Key) }
	case "keeper":
		t.keeper(s, false)
	case "escalate":
		t.teamReply(&pb.TeamReply{Message: p.Message})
	default:
		t.reply = &pb.Envelope{Body: rep.GetBody()}
	}
}
