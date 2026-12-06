package hub

import (
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestUnconfirmedTranscriptAnswer(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	open := &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
		EnvId: "native", Interaction: &pb.Interaction{Id: "ix_question", Session: &pb.SessionRef{SessionId: "codex:a"}, Via: pb.InteractionVia_INTERACTION_VIA_TRANSCRIPT},
	}}}
	d.send(t, open)
	waitFor(t, "card", func() bool { return th.fleet.ix("ix_question") != nil })
	d.mu.Lock()
	d.resolveErr = &protocol.Error{Msg: &pb.Error{Code: protocol.CodeRefused, InFlight: true, Detail: &pb.Error_Refusal{Refusal: &pb.SendRefusal{
		Refusal: pb.Refusal_REFUSAL_NOT_SUBMITTED, Delivery: pb.Delivery_DELIVERY_UNKNOWN,
	}}}}
	d.mu.Unlock()
	req := &pb.ResolveInteraction{InteractionId: "ix_question", RequestId: "answer", Resolution: answer("blue")}
	if err := th.resolve(&Device{ID: "phone"}, req); protocol.CodeOf(err) != protocol.CodeRefused {
		t.Fatalf("answer returned %v", err)
	}
	<-d.resolves
	if err := th.resolve(&Device{ID: "phone"}, req); protocol.CodeOf(err) != protocol.CodeRefused {
		t.Fatalf("same answer id returned %v", err)
	}
	if st := th.fleet.ix("ix_question").State; st != pb.InteractionState_INTERACTION_STATE_RESOLVED {
		t.Fatalf("card reopened after a possible send: %v", st)
	}
	d.send(t, open)
	waitFor(t, "question still waiting after the daemon's grace period", func() bool { return th.fleet.ix("ix_question").State == pb.InteractionState_INTERACTION_STATE_PENDING })
	if err := th.resolve(&Device{ID: "phone"}, req); protocol.CodeOf(err) != protocol.CodeRefused {
		t.Fatalf("replayed answer after re-announcement returned %v", err)
	}
	select {
	case <-d.resolves:
		t.Fatal("old answer automatically typed again")
	default:
	}
	d.mu.Lock()
	d.resolveErr = nil
	d.mu.Unlock()
	req.RequestId = "new-answer"
	if err := th.resolve(&Device{ID: "phone"}, req); err != nil {
		t.Fatalf("new answer to the re-announced question: %v", err)
	}
}
