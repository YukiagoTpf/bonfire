package hub

import (
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestTeamSendAndStopFollowWorkingContinuation(t *testing.T) {
	r := keeperLeaderWorker(t)
	const oldID, newID = "claude:s2", "claude:s2c"
	r.rmu.Lock()
	delete(r.report, oldID)
	r.rmu.Unlock()
	r.follows(oldID, newID)
	r.put(t, &pb.DaemonSession{
		SessionId: newID, Agent: "claude", Cwd: "/home/me/proj",
		WorkspaceName: "proj", PaneId: "w1:p3", HostStatus: pb.HostStatus_HOST_STATUS_WORKING,
	})
	waitFor(t, "working continuation", func() bool {
		return r.sum(oldID).GetContinuedBy() == newID &&
			r.sum(newID).GetParent().GetSessionId() == "claude:s1"
	})

	// The daemon refuses writes or stops addressed to the ended session.
	r.d.mu.Lock()
	onRequest := r.d.onRequest
	r.d.onRequest = func(req *pb.Envelope) (*pb.Envelope, error) {
		if req.GetSendMessage().GetSession().GetSessionId() == oldID ||
			req.GetEndSession().GetSession().GetSessionId() == oldID {
			return nil, protocol.Errorf(protocol.CodeRefused, "the agent is not running")
		}
		return onRequest(req)
	}
	r.d.mu.Unlock()

	t.Run("send", func(t *testing.T) {
		_, err := r.team(t, "claude:s1", &pb.TeamRequest{Op: &pb.TeamRequest_Send{
			Send: &pb.TeamSend{Session: oldID, Text: "continue with tests"},
		}})
		if err != nil {
			t.Fatal(err)
		}
		m := <-r.d.sends
		if m.GetSession().GetSessionId() != newID || m.GetSession().GetEnvId() != r.envOf(newID) {
			t.Fatalf("send targeted %v", m.GetSession())
		}
	})
	t.Run("stop", func(t *testing.T) {
		_, err := r.team(t, "claude:s1", &pb.TeamRequest{Op: &pb.TeamRequest_Stop{
			Stop: &pb.TeamStop{Session: oldID},
		}})
		if err != nil {
			t.Fatal(err)
		}
		m := <-r.ends
		if m.GetSession().GetSessionId() != newID || m.GetSession().GetEnvId() != r.envOf(newID) || !m.GetForce() {
			t.Fatalf("stop targeted %v (force=%v)", m.GetSession(), m.GetForce())
		}
	})
}
