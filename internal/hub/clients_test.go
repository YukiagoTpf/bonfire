package hub

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// fakeClient is the app end of a client connection.
type fakeClient struct {
	conn *protocol.Conn
	mu   sync.Mutex
	evs  []*pb.Envelope
	gone chan struct{}
}

func (f *fakeClient) HandleRequest(ctx context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	return nil, protocol.Errorf(protocol.CodeUnsupported, "fake")
}

func (f *fakeClient) HandleEvent(ctx context.Context, ev *pb.Envelope) {
	f.mu.Lock()
	f.evs = append(f.evs, ev)
	f.mu.Unlock()
}

// take waits for n events and returns them, clearing the buffer.
func (f *fakeClient) take(t *testing.T, n int) []*pb.Envelope {
	t.Helper()
	var out []*pb.Envelope
	waitFor(t, "client events", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		if len(f.evs) < n {
			return false
		}
		out, f.evs = f.evs[:n], f.evs[n:]
		return true
	})
	return out
}

func (f *fakeClient) call(t *testing.T, body *pb.Envelope) (*pb.Envelope, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return f.conn.Call(ctx, body)
}

func (th *testHub) client(t *testing.T, role pb.DeviceRole) *fakeClient {
	t.Helper()
	f, _ := th.clientWith(t, role, nil)
	return f
}

// clientWith connects a client whose hello edit changes, and returns its
// welcome too.
func (th *testHub) clientWith(t *testing.T, role pb.DeviceRole, edit func(*pb.ClientHello)) (*fakeClient, *pb.Welcome) {
	t.Helper()
	code, _ := th.store.CreatePairCode(role, "phone", time.Minute)
	dev, _, err := th.store.RedeemPairCode(code, "android")
	if err != nil {
		t.Fatal(err)
	}
	a, b := protocol.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	f := &fakeClient{gone: make(chan struct{})}
	go func() {
		th.ServeClient(ctx, a, dev)
		close(f.gone)
	}()
	f.conn = protocol.NewConn(b, f, nil)
	go f.conn.Run(ctx)
	t.Cleanup(func() {
		cancel()
		<-f.gone
	})
	hello := &pb.ClientHello{ProtocolVersion: protocol.Version, Platform: "cli"}
	if edit != nil {
		edit(hello)
	}
	reply, err := f.call(t, &pb.Envelope{Body: &pb.Envelope_ClientHello{ClientHello: hello}})
	if err != nil {
		t.Fatal(err)
	}
	w := reply.GetWelcome()
	if w.HubId != th.ID || w.Role != role || w.DeviceId != dev.ID {
		t.Fatalf("welcome %v", w)
	}
	return f, w
}

func subscribe(topic string, since uint64, history string) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_Subscribe{Subscribe: &pb.Subscribe{Topic: topic, Since: since, History: history}}}
}

// feedSession reports the fixture transcript of claude:a.
func feedSession(t *testing.T, d *fakeDaemon, items []*pb.Item, prev, cur string) {
	t.Helper()
	d.send(t, &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
		EnvId: "native", SessionId: "claude:a", History: "h1", PrevCursor: prev, Cursor: cur, Items: items,
	}}})
	if a := <-d.acks; a.Resync {
		t.Fatalf("ack %v", a)
	}
}

func TestEarlySubscriberGetsHistoryBeforeReconnect(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", HostStatus: pb.HostStatus_HOST_STATUS_WORKING}))
	key := th.skey("claude:a")
	waitFor(t, "session", func() bool { return th.fleet.session(key) != nil })

	topic := "session/" + key
	c := th.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
	if _, err := c.call(t, subscribe(topic, 0, "")); err != nil {
		t.Fatal(err)
	}
	if snap := c.take(t, 1)[0].GetSessionSnapshot(); snap == nil || snap.GetHistory() != "" || snap.GetToSeq() != 0 {
		t.Fatalf("expected empty initial snapshot, got %v", snap)
	}

	d.send(t, &pb.Envelope{Body: &pb.Envelope_LiveTail{LiveTail: &pb.LiveTail{
		Session: splitKey(key), Text: "starting",
	}}})
	if tail := c.take(t, 1)[0].GetLiveTail(); tail.GetText() != "starting" {
		t.Fatalf("expected live tail, got %v", tail)
	}
	feedSession(t, d, []*pb.Item{{
		Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "start", TurnStart: true,
	}}, "", "1")
	ev := c.take(t, 1)[0]
	snap := ev.GetSessionSnapshot()
	if snap == nil || snap.GetHistory() != "h1" || snap.GetToSeq() != 0 || snap.GetRewritten() {
		t.Fatalf("expected history snapshot before first items, got %T (history %q, to %d, rewritten %t)",
			ev.GetBody(), snap.GetHistory(), snap.GetToSeq(), snap.GetRewritten())
	}
	items := c.take(t, 1)[0].GetSessionItems()
	if items.GetHistory() != snap.GetHistory() || items.GetFromSeq() != 1 || items.GetToSeq() != 1 {
		t.Fatalf("expected first items for %q, got %v", snap.GetHistory(), items)
	}
	evs := c.take(t, 2)
	if evs[0].GetTurnUpdate() == nil || evs[1].GetLiveTail().GetText() != "starting" {
		t.Fatalf("expected live tail to survive the history snapshot, got %v", evs)
	}
	c.conn.Close("offline")
	<-c.gone

	d.send(t, &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
		EnvId: "native", SessionId: "claude:a", History: "h2", Cursor: "2", Rewritten: true,
	}}})
	if ack := <-d.acks; ack.GetResync() || ack.GetHistory() != "h2" {
		t.Fatalf("expected rewritten history acknowledgement, got %v", ack)
	}
	reconnected := th.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
	if _, err := reconnected.call(t, subscribe(topic, items.GetToSeq(), snap.GetHistory())); err != nil {
		t.Fatal(err)
	}
	if updated := reconnected.take(t, 1)[0].GetSessionSnapshot(); !updated.GetRewritten() || updated.GetHistory() != "h2" {
		t.Fatalf("expected reconnect to invalidate the old history, got %v", updated)
	}
}

func TestClientSubscriptions(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", HostStatus: pb.HostStatus_HOST_STATUS_WORKING}))
	items := fixtureItems(t)
	feedSession(t, d, items[:40], "", "1")

	c := th.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
	if _, err := c.call(t, subscribe("fleet", 0, "")); err != nil {
		t.Fatal(err)
	}
	full := c.take(t, 1)[0].GetFleetUpdate()
	if !full.Full || len(full.Sessions) != 1 || len(full.Machines) != 1 || len(full.Envs) != 2 {
		t.Fatalf("full fleet %v", full)
	}

	topic := "session/" + th.skey("claude:a")
	if _, err := c.call(t, subscribe(topic, 0, "")); err != nil {
		t.Fatal(err)
	}
	evs := c.take(t, 2)
	snap := evs[0].GetSessionSnapshot()
	if snap == nil || snap.ToSeq != 40 || snap.Rewritten || len(snap.Turns) == 0 {
		t.Fatalf("snapshot %v", evs[0])
	}
	latest := snap.Turns[len(snap.Turns)-1]
	// A fresh view gets the items of the latest turn.
	if back := evs[1].GetSessionItems(); !back.Backlog || back.FromSeq != latest.SeqFrom || back.ToSeq != 40 {
		t.Fatalf("backlog %v", evs[1])
	}

	// Live: new items, the turns they changed, and the fleet summary.
	feedSession(t, d, items[40:], "1", "2")
	var live *pb.SessionItems
	var turns *pb.TurnUpdate
	for _, ev := range c.take(t, 3) {
		if ev.GetSessionItems() != nil {
			live = ev.GetSessionItems()
		}
		if ev.GetTurnUpdate() != nil {
			turns = ev.GetTurnUpdate()
		}
	}
	if live == nil || live.FromSeq != 41 || live.Backlog || turns == nil || len(turns.Turns) == 0 {
		t.Fatalf("live %v turns %v", live, turns)
	}

	// Resume: only what is missing.
	c2 := th.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
	c2.call(t, subscribe(topic, 45, "h1"))
	evs = c2.take(t, 2)
	if back := evs[1].GetSessionItems(); back.FromSeq != 46 || back.ToSeq != uint64(len(items)) {
		t.Fatalf("resume %v", back)
	}
	// And only the turns that changed after 45 (F14).
	for _, tn := range evs[0].GetSessionSnapshot().GetTurns() {
		if tn.SeqTo <= 45 {
			t.Fatalf("resent turn %s (to %d)", tn.TurnId, tn.SeqTo)
		}
	}
	if len(evs[0].GetSessionSnapshot().GetTurns()) == 0 {
		t.Fatal("no changed turns")
	}
	// Another history means the client's copy is stale.
	c2.call(t, subscribe(topic, 45, "old"))
	if snap := c2.take(t, 2)[0].GetSessionSnapshot(); !snap.Rewritten {
		t.Fatal("a different history must be reported as rewritten")
	}

	// Paging.
	reply, err := c.call(t, &pb.Envelope{Body: &pb.Envelope_TurnsPageRequest{TurnsPageRequest: &pb.TurnsPageRequest{
		Session: splitKey(th.skey("claude:a")), BeforeTurnId: latest.TurnId, Limit: 2,
	}}})
	if err != nil {
		t.Fatal(err)
	}
	if p := reply.GetTurnsPage(); len(p.Turns) != 2 || !p.HasMore || p.Turns[1].SeqFrom >= latest.SeqFrom {
		t.Fatalf("turns page %v", p)
	}
	reply, err = c.call(t, &pb.Envelope{Body: &pb.Envelope_ItemsRequest{ItemsRequest: &pb.ItemsRequest{
		Session: splitKey(th.skey("claude:a")), AfterSeq: 10, Limit: 5,
	}}})
	if err != nil {
		t.Fatal(err)
	}
	if p := reply.GetItemsPage(); len(p.Items) != 5 || p.Items[0].Seq != 11 || p.ToSeq != 15 || !p.MoreAfter {
		t.Fatalf("items page %v", p)
	}

	// Fleet resume from a revision.
	rev := full.Rev
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", HostStatus: pb.HostStatus_HOST_STATUS_IDLE}))
	waitFor(t, "idle", func() bool { return th.fleet.session(th.skey("claude:a")).HostStatus == pb.HostStatus_HOST_STATUS_IDLE })
	c3 := th.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
	c3.call(t, subscribe("fleet", rev, ""))
	if u := c3.take(t, 1)[0].GetFleetUpdate(); u.Full || len(u.Sessions) != 1 || len(u.Machines) != 0 {
		t.Fatalf("delta fleet %v", u)
	}
}

func TestClientActions(t *testing.T) {
	th := newTestHub(t)
	d := th.connect(t)
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", HostStatus: pb.HostStatus_HOST_STATUS_IDLE}))
	waitFor(t, "session", func() bool { return th.fleet.session(th.skey("claude:a")) != nil })
	c := th.client(t, pb.DeviceRole_DEVICE_ROLE_LIMITED)
	th.mu.Lock()
	if th.answerers != 1 {
		t.Errorf("answerers %d", th.answerers)
	}
	th.mu.Unlock()

	send := &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
		Session: splitKey(th.skey("claude:a")), Text: "hi", ClientMsgId: "m1",
	}}}
	for i := 0; i < 2; i++ {
		reply, err := c.call(t, send)
		if err != nil || reply.GetSendResult().GetDelivery() != pb.Delivery_DELIVERY_YES {
			t.Fatalf("send %d: %v %v", i, reply, err)
		}
	}
	if got := <-d.sends; got.Text != "hi" {
		t.Fatalf("forwarded %v", got)
	}
	select {
	case m := <-d.sends:
		t.Fatalf("a retried client_msg_id must not be typed again: %v", m)
	default:
	}

	_, err := c.call(t, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{MachineId: th.dev.ID, EnvId: "native"}}})
	if protocol.CodeOf(err) != protocol.CodeForbidden {
		t.Fatalf("limited devices may not start sessions: %v", err)
	}

	d.disconnect()
	_, err = c.call(t, &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
		Session: splitKey(th.skey("claude:a")), Text: "hi", ClientMsgId: "m2",
	}}})
	if protocol.CodeOf(err) != protocol.CodeEnvOffline {
		t.Fatalf("offline machine: %v", err)
	}

	c.conn.Close("bye")
	<-c.gone
	th.mu.Lock()
	defer th.mu.Unlock()
	if th.answerers != 0 {
		t.Fatalf("answerers after disconnect: %d", th.answerers)
	}
}

func TestClientMustSayHello(t *testing.T) {
	th := newTestHub(t)
	a, b := protocol.Pipe()
	dev := &Device{ID: "d1", Role: pb.DeviceRole_DEVICE_ROLE_OWNER}
	go th.ServeClient(context.Background(), a, dev)
	f := &fakeClient{}
	f.conn = protocol.NewConn(b, f, nil)
	go f.conn.Run(context.Background())
	defer f.conn.Close("bye")
	if _, err := f.call(t, subscribe("fleet", 0, "")); protocol.CodeOf(err) != protocol.CodeUnauthenticated {
		t.Fatalf("got %v", err)
	}
}
