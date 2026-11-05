package hub

import (
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"google.golang.org/protobuf/proto"
)

func testBoard() *pb.Board {
	return &pb.Board{Columns: []*pb.BoardColumn{
		{Id: "todo", Name: "待处理", Droppable: true},
		{Id: "doing", Name: "进行中"},
		{Id: "done", Name: "完成", Terminal: true, Droppable: true, Confirm: true},
	}}
}

func TestBoard(t *testing.T) {
	th := newTestHub(t)
	const env = "plugin:echo"
	moves := make(chan *pb.MoveCard, 4)
	d := th.connectWith(t, func(hello *pb.DaemonHello) {
		hello.Envs = append(hello.Envs, &pb.EnvInfo{EnvId: env, Status: pb.EnvStatus_ENV_STATUS_ONLINE, HostKind: "echo",
			Caps: []string{protocol.EnvCapBoard}, Board: testBoard()})
	})
	d.mu.Lock()
	d.onRequest = func(req *pb.Envelope) (*pb.Envelope, error) {
		if m := req.GetMoveCard(); m != nil {
			moves <- m
			return &pb.Envelope{Body: &pb.Envelope_Ok{Ok: &pb.Ok{}}}, nil
		}
		return nil, nil
	}
	d.mu.Unlock()
	d.send(t, &pb.Envelope{Body: &pb.Envelope_SessionsReport{SessionsReport: &pb.SessionsReport{EnvId: env, Sessions: []*pb.DaemonSession{
		{SessionId: "echo:1", Agent: "echo", HostStatus: pb.HostStatus_HOST_STATUS_IDLE, BoardColumn: "todo"},
	}}}})
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", HostStatus: pb.HostStatus_HOST_STATUS_IDLE}))
	key := th.dev.ID + "/" + env + "/echo:1"
	waitFor(t, "the card in its column", func() bool { return th.fleet.session(key).GetBoardColumn() == "todo" })
	waitFor(t, "the native session", func() bool { return th.fleet.session(th.skey("claude:a")) != nil })

	// The hub keeps the board with the environment, and in its store.
	_, envs, err := th.store.Machines()
	if err != nil {
		t.Fatal(err)
	}
	var stored *pb.Env
	for _, e := range envs {
		if e.EnvId == env {
			stored = e
		}
	}
	if !proto.Equal(stored.GetBoard(), testBoard()) {
		t.Fatalf("stored board %v", stored.GetBoard())
	}

	plugin := &pb.SessionRef{MachineId: th.dev.ID, EnvId: env, SessionId: "echo:1"}
	move := func(c *fakeClient, ref *pb.SessionRef, col string) error {
		_, err := c.call(t, &pb.Envelope{Body: &pb.Envelope_MoveCard{MoveCard: &pb.MoveCard{Session: ref, Column: col}}})
		return err
	}
	owner := th.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
	if err := move(owner, plugin, "done"); err != nil {
		t.Fatalf("move: %v", err)
	}
	if m := <-moves; m.GetColumn() != "done" || m.GetSession().GetSessionId() != "echo:1" {
		t.Fatalf("the plugin got %v", m)
	}
	limited := th.client(t, pb.DeviceRole_DEVICE_ROLE_LIMITED)
	if err := move(limited, plugin, "todo"); err != nil {
		t.Fatalf("move by a limited device: %v", err)
	}
	<-moves

	for _, c := range []struct {
		what string
		ref  *pb.SessionRef
		col  string
		code string
	}{
		{"into a column cards cannot go", plugin, "doing", protocol.CodeInvalid},
		{"into no such column", plugin, "nope", protocol.CodeInvalid},
		{"in an environment without a board", &pb.SessionRef{MachineId: th.dev.ID, EnvId: "native", SessionId: "claude:a"}, "todo", protocol.CodeUnsupported},
		{"of no such session", &pb.SessionRef{MachineId: th.dev.ID, EnvId: env, SessionId: "echo:9"}, "todo", protocol.CodeNotFound},
	} {
		if err := move(owner, c.ref, c.col); protocol.CodeOf(err) != c.code {
			t.Errorf("move %s: %v, want %s", c.what, err, c.code)
		}
	}
	if len(moves) != 0 {
		t.Fatal("a refused move reached the plugin")
	}

	// The column changes when the plugin says so.
	d.send(t, &pb.Envelope{Body: &pb.Envelope_SessionsReport{SessionsReport: &pb.SessionsReport{EnvId: env, Sessions: []*pb.DaemonSession{
		{SessionId: "echo:1", Agent: "echo", HostStatus: pb.HostStatus_HOST_STATUS_IDLE, BoardColumn: "done"},
	}}}})
	waitFor(t, "the card moved", func() bool { return th.fleet.session(key).GetBoardColumn() == "done" })
	if !th.onBoard(plugin) || th.onBoard(&pb.SessionRef{MachineId: th.dev.ID, EnvId: "native"}) {
		t.Fatal("which sessions are on a board")
	}

	// A board without the capability is not one.
	d.send(t, &pb.Envelope{Body: &pb.Envelope_EnvUpdate{EnvUpdate: &pb.EnvUpdate{Env: &pb.EnvInfo{
		EnvId: env, Status: pb.EnvStatus_ENV_STATUS_ONLINE, HostKind: "echo", Board: testBoard()}}}})
	waitFor(t, "the capability gone", func() bool { return !th.onBoard(plugin) })
	if err := move(owner, plugin, "done"); protocol.CodeOf(err) != protocol.CodeUnsupported {
		t.Fatalf("move without the capability: %v", err)
	}
}
