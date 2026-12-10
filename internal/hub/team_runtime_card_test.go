package hub

import (
	"testing"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestRuntimeWorkerPermissionAfterPlacement(t *testing.T) {
	r := keeperLeaderWorker(t)
	const worker = "agy:worker"
	const prompt = "run the checks"
	const cardID = "ix_runtime_worker"
	r.follows("claude:s1", worker)
	parentAtPrompt := make(chan string, 1)
	open := func() {
		parentAtPrompt <- r.sum(worker).GetParent().GetSessionId()
		r.d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
			EnvId: "runtime", Interaction: &pb.Interaction{
				Id: cardID, Session: &pb.SessionRef{SessionId: worker}, Via: pb.InteractionVia_INTERACTION_VIA_RUNTIME,
				Content: &pb.Interaction_Permission{Permission: &pb.PermissionRequest{ToolName: "run_command", Summary: "printf hello"}},
			},
		}}})
	}
	r.d.mu.Lock()
	r.d.onRequest = func(req *pb.Envelope) (*pb.Envelope, error) {
		if m := req.GetStartSession(); m != nil {
			r.put(t, &pb.DaemonSession{SessionId: worker, Agent: "agy", TeamRole: m.Role, HostStatus: pb.HostStatus_HOST_STATUS_WORKING})
			waitFor(t, "the runtime's session report", func() bool { return r.sum(worker) != nil })
			if m.Prompt != "" {
				open()
				waitFor(t, "the early permission card", func() bool { return r.fleet.ix(cardID) != nil })
			}
			return &pb.Envelope{Body: &pb.Envelope_SessionSummary{SessionSummary: &pb.SessionSummary{Ref: &pb.SessionRef{SessionId: worker}}}}, nil
		}
		if m := req.GetSendMessage(); m.GetSession().GetSessionId() == worker && m.GetText() == prompt {
			open()
		}
		return nil, nil
	}
	r.d.mu.Unlock()

	_, err := r.team(t, "claude:s1", &pb.TeamRequest{Op: &pb.TeamRequest_Spawn{Spawn: &pb.TeamSpawn{Launcher: "agy", Prompt: prompt}}})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case parent := <-parentAtPrompt:
		if parent != "claude:s1" {
			t.Fatalf("worker received its first prompt with parent %q, want claude:s1", parent)
		}
	default:
		t.Fatal("worker did not receive the first prompt")
	}
	waitFor(t, "permission assigned to Leader", func() bool {
		return r.fleet.ix(cardID).GetHandledBy().GetSessionId() == "claude:s1"
	})
	if got := r.sum(worker).GetAttention(); got != pb.Attention_ATTENTION_TEAM {
		t.Fatalf("worker attention = %v, want team", got)
	}
	if n := r.fleet.count(func(ev *pb.Envelope) bool {
		for _, ix := range ev.GetFleetUpdate().GetInteractions() {
			if ix.GetId() == cardID && ix.GetHandledBy() == nil {
				return true
			}
		}
		return false
	}); n != 0 {
		t.Fatalf("published the permission as a user card %d times", n)
	}

	r.clock.add(defaultEscalateAfter)
	r.teamSweep()
	waitFor(t, "permission passed to Keeper", func() bool {
		return r.fleet.ix(cardID).GetHandledBy().GetSessionId() == "claude:k"
	})
	r.clock.add(defaultEscalateAfter)
	r.teamSweep()
	waitFor(t, "permission passed to user", func() bool {
		return r.fleet.ix(cardID).GetHandledBy() == nil && r.sum("claude:k").GetEscalation().GetInteractionId() == cardID
	})
}
