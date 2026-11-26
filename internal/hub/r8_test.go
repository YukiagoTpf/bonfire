package hub

import (
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Round-8 review repro. Neither shipped App declares CapRuntime, so both
// are "legacy" here. A headless Codex session's drain fails (wake failed,
// delivery unknown...): RuntimeEnv marks the head failed, reports the
// session's own status (IDLE) and announces the queue again, with a notice
// telling the user to withdraw it or send it now; everything sent later
// waits behind it. The App dropped its own "排队中" once the session was
// no longer working, and the hub now hides the runtime queue from it: the
// user sees no queued message to withdraw or send, and every new message
// silently joins a queue that never moves.
func TestR8LegacyAppSeesNoFailedRuntimeQueue(t *testing.T) {
	th := newTestHub(t)
	d := th.connectWith(t, func(h *pb.DaemonHello) {
		h.Capabilities = append(h.Capabilities, protocol.CapRuntime)
		h.Envs[0].HostKind = "herdr"
		h.Envs = append(h.Envs, &pb.EnvInfo{EnvId: "runtime", Status: pb.EnvStatus_ENV_STATUS_ONLINE, HostKind: "runtime"})
	})
	cLegacy, _ := th.clientWith(t, pb.DeviceRole_DEVICE_ROLE_OWNER, nil)
	report := func(st pb.HostStatus) {
		d.send(t, &pb.Envelope{Body: &pb.Envelope_SessionsReport{SessionsReport: &pb.SessionsReport{EnvId: "runtime", Sessions: []*pb.DaemonSession{
			{SessionId: "codex:a", Agent: "codex", HostStatus: st},
		}}}})
	}
	prev := ""
	items := func(cursor string, its ...*pb.Item) {
		d.send(t, &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
			EnvId: "runtime", SessionId: "codex:a", History: "h1", PrevCursor: prev, Cursor: cursor, Items: its}}})
		prev = cursor
		<-d.acks
	}
	key := th.dev.ID + "/runtime/codex:a"
	report(pb.HostStatus_HOST_STATUS_WORKING)
	items("1",
		&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "go", TurnStart: true},
		&pb.Item{Kind: pb.ItemKind_ITEM_KIND_MARKER, NoticeKind: "queue_add", Text: "next"})
	waitFor(t, "queued while working", func() bool { return len(th.fleet.session(key).GetQueued()) == 1 })
	// failQueueHead: the session's own status, then the queue again.
	report(pb.HostStatus_HOST_STATUS_IDLE)
	waitFor(t, "idle", func() bool { return th.fleet.session(key).GetHostStatus() == pb.HostStatus_HOST_STATUS_IDLE })
	items("2",
		&pb.Item{Kind: pb.ItemKind_ITEM_KIND_NOTICE, Role: pb.Role_ROLE_SYSTEM, Text: "排队的消息没发出去：会话没能恢复。可以撤回，或点立即发送重试；后面排队的消息会等你处理完再发", IsError: true},
		&pb.Item{Kind: pb.ItemKind_ITEM_KIND_MARKER, NoticeKind: "queue_take", Text: "next"},
		&pb.Item{Kind: pb.ItemKind_ITEM_KIND_MARKER, NoticeKind: "queue_add", Text: "next"})
	waitFor(t, "hub keeps the failed queue", func() bool { return len(th.fleet.session(key).GetQueued()) == 1 })

	if _, err := cLegacy.call(t, subscribe("fleet", 0, "")); err != nil {
		t.Fatal(err)
	}
	for _, s := range cLegacy.take(t, 1)[0].GetFleetUpdate().GetSessions() {
		if s.GetRef().GetSessionId() == "codex:a" && len(s.GetQueued()) == 0 {
			t.Fatalf("an idle session with a failed queue shows the App no queue (status %v): nothing to withdraw or send now", s.GetHostStatus())
		}
	}
}
