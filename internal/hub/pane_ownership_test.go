package hub

import (
	"testing"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestUnverifiedPaneKeepsSessionAndOpenTurn(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	const sid = "codex:example"
	key := th.skey(sid)
	report := func(st pb.HostStatus, pane string) {
		t.Helper()
		d.send(t, sessionsReport(&pb.DaemonSession{SessionId: sid, Agent: "codex", PaneId: pane, HostStatus: st}))
		waitFor(t, st.String(), func() bool {
			s := th.fleet.session(key)
			return s.GetHostStatus() == st && s.GetPaneId() == pane
		})
	}
	report(pb.HostStatus_HOST_STATUS_WORKING, "p1")
	d.send(t, &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
		EnvId: "native", SessionId: sid, History: "h1", Cursor: "1",
		Items: []*pb.Item{{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "Check the logs."}},
	}}})
	if ack := <-d.acks; ack.Resync {
		t.Fatalf("ack = %v", ack)
	}
	report(pb.HostStatus_HOST_STATUS_PANE_UNVERIFIED, "")
	if state := th.fleet.session(key).GetState(); state != pb.SessionState_SESSION_STATE_UNKNOWN {
		t.Fatalf("state = %v", state)
	}
	th.clock.add(time.Minute)
	th.closeStalled()
	turns, err := th.store.Turns(key, 0, 1)
	if err != nil || len(turns) != 1 || turns[0].State != pb.TurnState_TURN_STATE_RUNNING {
		t.Fatalf("turns = %v, %v", turns, err)
	}
	report(pb.HostStatus_HOST_STATUS_WORKING, "p2")
}
