package hub

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/YukiagoTpf/bonfire/internal/certpin"
	"github.com/YukiagoTpf/bonfire/internal/hubplugin"
	"github.com/YukiagoTpf/bonfire/internal/pairing"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == hubplugin.BootstrapCommand {
		if err := hubplugin.SandboxExec(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	// The test binary stands in for tailcat (TestHubLinkThroughTailcat).
	if target := os.Getenv("BONFIRE_FAKE_TAILCAT"); target != "" {
		os.Exit(fakeTailcat(target, os.Args[1:]))
	}
	os.Exit(m.Run())
}

// linkPair is a remote hub with a machine "mac" (its daemon connected and
// one session), served over HTTP, and a hub that chains it.
type linkPair struct {
	remote, agg *testHub
	daemon      *fakeDaemon
	link        *Device // the remote hub's hublink device
	cfg         LinkConfig
	// The chained machine and session, as the aggregating hub names them.
	machine, key string
}

func init() {
	linkCheckEvery = 20 * time.Millisecond
	linkTokenWait = 50 * time.Millisecond
}

// chat is a finished turn.
func chat(prompt, answer string) []*pb.Item {
	return []*pb.Item{
		{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: prompt, TurnStart: true},
		{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_ASSISTANT, Text: answer},
		{Kind: pb.ItemKind_ITEM_KIND_MARKER, Role: pb.Role_ROLE_SYSTEM, TurnEnd: true},
	}
}

// newRemote is a hub with machine "mac" and a session claude:a on it.
func newRemote(t *testing.T) (*testHub, *fakeDaemon) {
	t.Helper()
	r := newTestHub(t)
	d := r.connectWith(t, func(h *pb.DaemonHello) { h.Capabilities = append(h.Capabilities, protocol.CapTunnel) })
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", Title: "fix the bug", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_IDLE}))
	feedSession(t, d, chat("fix it", "done"), "", "c1")
	return r, d
}

// linkToken issues a hublink token on r and redeems it over HTTP, the way
// `firelink link token` and `firelink link add` do.
func linkToken(t *testing.T, r *testHub, url, pin string, scope LinkScope) (*Device, string) {
	t.Helper()
	code, err := r.store.CreateScopedPairCode(pb.DeviceRole_DEVICE_ROLE_HUBLINK, "vps", scope.String(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := pairing.Redeem(context.Background(), url, code, "firelink", pin)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Role != "hublink" || resp.HubID != r.ID || !strings.HasPrefix(resp.DeviceID, "l") {
		t.Fatalf("redeemed %+v", resp)
	}
	file := filepath.Join(t.TempDir(), "work.token")
	if err := os.WriteFile(file, []byte(resp.Token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	devs, _ := r.store.Devices()
	for _, d := range devs {
		if d.ID == resp.DeviceID {
			return d, file
		}
	}
	t.Fatal("no hublink device")
	return nil, ""
}

// chain starts the aggregating hub's link and stops it at the end.
func chain(t *testing.T, agg *testHub, cfg LinkConfig) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	agg.RunLinks(ctx, []LinkConfig{cfg})
	t.Cleanup(func() {
		cancel()
		agg.mu.Lock()
		ups := agg.uplinks
		agg.mu.Unlock()
		for _, u := range ups {
			<-u.done
		}
	})
}

func newLinkPair(t *testing.T, scope func(r *testHub) LinkScope) *linkPair {
	t.Helper()
	r, d := newRemote(t)
	srv := httptest.NewServer(r.Handler())
	t.Cleanup(srv.Close)
	dev, file := linkToken(t, r, srv.URL, "", scope(r))
	lp := &linkPair{remote: r, daemon: d, link: dev, agg: newTestHub(t),
		cfg: LinkConfig{Name: "work", URL: srv.URL, TokenFile: file}}
	lp.machine = chainedID(r.ID, r.dev.ID)
	lp.key = lp.machine + "/native/claude:a"
	chain(t, lp.agg, lp.cfg)
	return lp
}

func ownScope(r *testHub) LinkScope { return LinkScope{Envs: []string{r.dev.ID}} }

func (lp *linkPair) linked(t *testing.T) {
	t.Helper()
	waitFor(t, "chained session", func() bool {
		s := lp.agg.fleet.session(lp.key)
		return s != nil && s.Title == "fix the bug" && s.LastText == "done"
	})
}

func (lp *linkPair) status(t *testing.T) LinkRow {
	t.Helper()
	row, err := lp.agg.store.Link(lp.cfg.Name)
	if err != nil {
		t.Fatal(err)
	}
	return row
}

func TestHubLinkFleetAndItems(t *testing.T) {
	var other *Device
	lp := newLinkPair(t, func(r *testHub) LinkScope {
		// A second machine the scope leaves out.
		code, _ := r.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_MACHINE, "secret-box", time.Minute)
		other, _, _ = r.store.RedeemPairCode(code, "linux")
		r.connectDev(t, other, nil)
		return ownScope(r)
	})
	lp.linked(t)
	m := lp.agg.fleet.machine(lp.machine)
	if m == nil || !m.Online || m.Name != "mac" || m.HubId != lp.remote.ID || m.HubName != lp.remote.Name || m.Os != "darwin" {
		t.Fatalf("chained machine %v", m)
	}
	if lp.agg.fleet.machine(chainedID(lp.remote.ID, other.ID)) != nil {
		t.Fatal("a machine outside the scope must not be chained")
	}
	if row := lp.status(t); row.Status != LinkConnected || row.RemoteID != lp.remote.ID {
		t.Fatalf("link row %+v", row)
	}
	items, err := lp.agg.store.Items(lp.key, 1, 0, 100)
	if err != nil || len(items) != 3 || items[1].Text != "done" {
		t.Fatalf("chained items %v %v", items, err)
	}

	// New items come on, with what the remote hub knows beyond them.
	lp.daemon.send(t, &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
		EnvId: "native", SessionId: "claude:a", History: "h1", PrevCursor: "c1", Cursor: "c2",
		Items: chat("and the tests", "green"), Meta: &pb.SessionMeta{Model: "claude-opus-5-5[1m]", ContextTokens: 1200},
	}}})
	<-lp.daemon.acks
	waitFor(t, "new items and settings", func() bool {
		s := lp.agg.fleet.session(lp.key)
		return s.LastText == "green" && s.Model == "claude-opus-5-5[1m]" && s.ContextTokens == 1200
	})
	if items, _ := lp.agg.store.Items(lp.key, 1, 0, 100); len(items) != 6 || items[5].Seq != 6 {
		t.Fatalf("items after the second turn: %d", len(items))
	}
	// A client of the aggregating hub reads them like any session's.
	c := lp.agg.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
	if _, err := c.call(t, subscribe("session/"+lp.key, 0, "")); err != nil {
		t.Fatal(err)
	}
	if snap := c.take(t, 1)[0].GetSessionSnapshot(); snap == nil || snap.ToSeq != 6 || len(snap.Turns) != 2 {
		t.Fatalf("snapshot %v", snap)
	}

	// Seen on the remote hub is seen here.
	lp.remote.markSeen(splitKey(lp.remote.skey("claude:a")))
	waitFor(t, "seen", func() bool { return lp.agg.fleet.session(lp.key).SeenAtMs == lp.remote.clock.now().UnixMilli() })

	// The machine leaves: offline here too.
	lp.daemon.disconnect()
	waitFor(t, "offline", func() bool {
		m := lp.agg.fleet.machine(lp.machine)
		s := lp.agg.fleet.session(lp.key)
		return !m.Online && s.State == pb.SessionState_SESSION_STATE_OFFLINE
	})
}

func TestHubLinkRequestsAndCards(t *testing.T) {
	lp := newLinkPair(t, ownScope)
	lp.linked(t)
	c := lp.agg.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)

	// A message goes to the remote machine, under its own ids there.
	ref := splitKey(lp.key)
	reply, err := c.call(t, &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: "hi", ClientMsgId: "m1"}}})
	if err != nil || reply.GetSendResult().GetDelivery() != pb.Delivery_DELIVERY_YES {
		t.Fatalf("send: %v %v", reply, err)
	}
	if m := <-lp.daemon.sends; m.Text != "hi" || m.GetSession().GetMachineId() != lp.remote.dev.ID {
		t.Fatalf("the machine got %v", m)
	}

	// The remote hub has nobody to answer but the link: it keeps the card.
	waitFor(t, "the link can answer", func() bool {
		lp.remote.mu.Lock()
		defer lp.remote.mu.Unlock()
		return lp.remote.canAnswerLocked()
	})
	openQuestion(lp.daemon, t, "ix_1")
	waitFor(t, "chained card", func() bool {
		ix := lp.agg.fleet.ix("ix_1")
		s := lp.agg.fleet.session(lp.key)
		return ix != nil && ix.State == pb.InteractionState_INTERACTION_STATE_PENDING && ix.Session.MachineId == lp.machine &&
			s.State == pb.SessionState_SESSION_STATE_NEEDS_YOU
	})
	if _, err := c.call(t, &pb.Envelope{Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{
		InteractionId: "ix_1", Resolution: answer("Blue"), RequestId: "r1"}}}); err != nil {
		t.Fatal(err)
	}
	if r := <-lp.daemon.resolves; r.InteractionId != "ix_1" || r.GetResolution().GetAnswers() == nil {
		t.Fatalf("the machine got %v", r)
	}
	if ix := lp.remote.fleet.ix("ix_1"); ix.State != pb.InteractionState_INTERACTION_STATE_RESOLVED || ix.ResolvedBy.GetDeviceId() != lp.link.ID {
		t.Fatalf("remote card %v", ix)
	}
	lp.daemon.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionClosed{InteractionClosed: &pb.InteractionClosed{
		EnvId: "native", InteractionId: "ix_1", Reason: pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_RESOLVED}}})
	waitFor(t, "answered here", func() bool {
		ix := lp.agg.fleet.ix("ix_1")
		return ix.State == pb.InteractionState_INTERACTION_STATE_RESOLVED && ix.ResolvedBy.GetDeviceName() == "phone" &&
			lp.agg.fleet.session(lp.key).PendingInteractions == 0
	})

	// A card answered on the remote hub by one of its own devices.
	openQuestion(lp.daemon, t, "ix_2")
	waitFor(t, "second card", func() bool {
		ix := lp.agg.fleet.ix("ix_2")
		return ix != nil && ix.State == pb.InteractionState_INTERACTION_STATE_PENDING
	})
	tablet := &Device{ID: "d-tablet", Name: "office tablet"}
	go lp.remote.resolve(tablet, &pb.ResolveInteraction{InteractionId: "ix_2", Resolution: answer("Red")})
	<-lp.daemon.resolves
	waitFor(t, "answered there", func() bool {
		ix := lp.agg.fleet.ix("ix_2")
		return ix.State == pb.InteractionState_INTERACTION_STATE_RESOLVED && ix.ResolvedBy.GetDeviceName() == "office tablet"
	})

	// Terminals: the remote machine streams to a client here.
	if _, err := c.call(t, &pb.Envelope{Body: &pb.Envelope_Subscribe{Subscribe: &pb.Subscribe{Topic: "terminal/" + lp.key}}}); err != nil {
		t.Fatal(err)
	}
	if o := <-lp.daemon.termOpens; o.GetSession().GetMachineId() != lp.remote.dev.ID || o.Control != nil {
		t.Fatalf("terminal open %v", o)
	}
	lp.daemon.send(t, &pb.Envelope{Body: &pb.Envelope_TerminalFrame{TerminalFrame: &pb.TerminalFrame{
		Session: &pb.SessionRef{EnvId: "native", SessionId: "claude:a"}, Epoch: "e1", Seq: 1, Full: true, Cols: 100, Rows: 30, Data: []byte("$ ")}}})
	waitFor(t, "frame", func() bool {
		for _, ev := range c.take(t, 1) {
			if f := ev.GetTerminalFrame(); f != nil && string(f.Data) == "$ " && f.Session.MachineId == lp.machine {
				return true
			}
		}
		return false
	})
}

func TestHubLinkFilesAndTunnels(t *testing.T) {
	lp := newLinkPair(t, ownScope)
	lp.linked(t)
	blobs, err := OpenBlobs(t.TempDir(), DefaultBlobsMax)
	if err != nil {
		t.Fatal(err)
	}
	lp.agg.SetBlobs(blobs)
	srv := httptest.NewServer(lp.agg.Handler())
	t.Cleanup(srv.Close)
	code, _ := lp.agg.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "phone", time.Minute)
	_, token, err := lp.agg.store.RedeemPairCode(code, "ios")
	if err != nil {
		t.Fatal(err)
	}
	s := &appTestServer{url: srv.URL}

	// Up to the remote machine, part by part through the remote hub.
	photo := bytes.Repeat([]byte("0123456789"), 150_000) // 1.5 MB: two parts
	q := url.Values{"session": {lp.key}, "name": {"shot.png"}}
	resp, body := s.do(t, "POST", "/v1/uploads?"+q.Encode(), token, bytes.NewReader(photo), http.Header{"Content-Type": {"image/png"}})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("upload: %d %s", resp.StatusCode, body)
	}
	lp.daemon.mu.Lock()
	got := lp.daemon.put[idOf(photo)+"/shot.png"]
	lp.daemon.mu.Unlock()
	if !bytes.Equal(got, photo) {
		t.Fatalf("the remote machine got %d bytes", len(got))
	}
	// Down from it: a file only the remote machine has.
	kept := bytes.Repeat([]byte("y"), 1_200_000)
	lp.daemon.mu.Lock()
	lp.daemon.kept[idOf(kept)] = kept
	lp.daemon.mu.Unlock()
	resp, body = s.do(t, "GET", "/v1/blobs/"+idOf(kept)+"?session="+url.QueryEscape(lp.key), token, nil, nil)
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, kept) {
		t.Fatalf("fetch: %d, %d bytes", resp.StatusCode, len(body))
	}

	// A port on the remote machine.
	c := lp.agg.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
	open := tunnelOpen(5173, "t1")
	open.GetTunnelOpen().MachineId = lp.machine
	if _, err := c.call(t, open); err != nil {
		t.Fatal(err)
	}
	o := <-lp.daemon.tunnelOpens
	if o.Port != 5173 || o.MachineId != lp.remote.dev.ID {
		t.Fatalf("the machine was asked %v", o)
	}
	c.conn.Notify(t.Context(), &pb.Envelope{Body: &pb.Envelope_TunnelData{TunnelData: &pb.TunnelData{TunnelId: "t1", Data: []byte("GET /")}}})
	if ev := (<-lp.daemon.tunnelEvs).GetTunnelData(); ev.TunnelId != o.TunnelId || string(ev.Data) != "GET /" {
		t.Fatalf("the machine got %v", ev)
	}
	lp.daemon.send(t, &pb.Envelope{Body: &pb.Envelope_TunnelData{TunnelData: &pb.TunnelData{TunnelId: o.TunnelId, Data: []byte("200 OK")}}})
	waitFor(t, "bytes back", func() bool {
		for _, ev := range c.take(t, 1) {
			if d := ev.GetTunnelData(); d != nil && d.TunnelId == "t1" && string(d.Data) == "200 OK" {
				return true
			}
		}
		return false
	})
}

func TestHubLinkRevoked(t *testing.T) {
	lp := newLinkPair(t, ownScope)
	lp.linked(t)
	if err := lp.remote.store.RevokeDevice(lp.link.ID); err != nil {
		t.Fatal(err)
	}
	lp.remote.closeRevoked()
	waitFor(t, "revoked link", func() bool { return lp.status(t).Status == LinkRevoked })
	waitFor(t, "chained machines gone", func() bool {
		return lp.agg.fleet.machine(lp.machine) == nil && lp.agg.fleet.session(lp.key) == nil
	})
	if items, _ := lp.agg.store.Items(lp.key, 1, 0, 10); len(items) != 0 {
		t.Fatal("a revoked link's items must go")
	}
	// The token is no good any more; the link waits for a new one.
	time.Sleep(200 * time.Millisecond)
	if st := lp.status(t).Status; st != LinkRevoked {
		t.Fatalf("status %q", st)
	}
}

func TestHubLinkDropAndBack(t *testing.T) {
	lp := newLinkPair(t, ownScope)
	lp.linked(t)
	if err := lp.agg.store.SetLinkOff(lp.cfg.Name, true); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "dropped", func() bool {
		return lp.status(t).Status == LinkDropped && lp.agg.fleet.machine(lp.machine) == nil && lp.agg.fleet.session(lp.key) == nil
	})
	waitFor(t, "the remote hub lets go", func() bool {
		lp.remote.mu.Lock()
		defer lp.remote.mu.Unlock()
		return len(lp.remote.peers) == 0
	})
	if err := lp.agg.store.SetLinkOff(lp.cfg.Name, false); err != nil {
		t.Fatal(err)
	}
	lp.linked(t)
}

func TestHubLinkReconnectGoesOn(t *testing.T) {
	lp := newLinkPair(t, ownScope)
	lp.linked(t)
	// The link breaks; the remote machine goes on meanwhile.
	lp.remote.mu.Lock()
	for p := range lp.remote.peers {
		p.conn.Close("test")
	}
	lp.remote.mu.Unlock()
	waitFor(t, "machine offline", func() bool { return !lp.agg.fleet.machine(lp.machine).Online })
	feedSession(t, lp.daemon, chat("next", "after the break"), "c1", "c2")
	waitFor(t, "back", func() bool {
		m := lp.agg.fleet.machine(lp.machine)
		return m.Online && lp.agg.fleet.session(lp.key).LastText == "after the break"
	})
	items, _ := lp.agg.store.Items(lp.key, 1, 0, 100)
	if len(items) != 6 {
		t.Fatalf("%d items after the reconnect, want 6", len(items))
	}
	for i, it := range items {
		if it.Seq != uint64(i+1) {
			t.Fatalf("item %d has seq %d", i, it.Seq)
		}
	}
	// Rewritten there: started over here.
	lp.daemon.send(t, &pb.Envelope{Body: &pb.Envelope_ItemsReport{ItemsReport: &pb.ItemsReport{
		EnvId: "native", SessionId: "claude:a", History: "h2", Cursor: "d1", Rewritten: true, Items: chat("again", "fresh")}}})
	<-lp.daemon.acks
	waitFor(t, "rewritten", func() bool {
		items, _ := lp.agg.store.Items(lp.key, 1, 0, 100)
		return len(items) == 3 && items[1].Text == "fresh"
	})
}

func TestHubLinkScope(t *testing.T) {
	sc := LinkScope{Envs: []string{"m1", "m2/wsl:Ubuntu"}}
	for _, c := range []struct {
		m, env string
		want   bool
	}{{"m1", "native", true}, {"m2", "wsl:Ubuntu", true}, {"m2", "native", false}, {"m3", "native", false}} {
		if got := sc.Env(c.m, c.env); got != c.want {
			t.Errorf("Env(%s, %s) = %v", c.m, c.env, got)
		}
	}
	if !sc.Machine("m2") || sc.Machine("m3") || sc.Role() != pb.DeviceRole_DEVICE_ROLE_OWNER {
		t.Fatal("scope")
	}
	back, err := ParseLinkScope(LinkScope{All: true, Limited: true}.String())
	if err != nil || !back.All || !back.Env("any", "native") || back.Role() != pb.DeviceRole_DEVICE_ROLE_LIMITED {
		t.Fatalf("parsed %+v %v", back, err)
	}

	// Machine ids cross a link both ways.
	env := &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: &pb.SessionRef{MachineId: "hub1:m1", EnvId: "native"}}}}
	out := remapped(env, func(id string) string { return strings.TrimPrefix(id, "hub1:") })
	if out.GetSendMessage().GetSession().GetMachineId() != "m1" || env.GetSendMessage().GetSession().GetMachineId() != "hub1:m1" {
		t.Fatal("remapped")
	}

	// The remote hub refuses what the scope leaves out, and machines of
	// hubs it chains itself.
	r, _ := newRemote(t)
	p := &linkPeer{h: r.Hub, scope: LinkScope{Envs: []string{"m-other"}}, dev: &Device{ID: "l1", Role: pb.DeviceRole_DEVICE_ROLE_OWNER}}
	p.welcomed.Store(true)
	_, err = p.HandleRequest(context.Background(), &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
		Session: splitKey(r.skey("claude:a")), Text: "hi"}}})
	if protocol.CodeOf(err) != protocol.CodeForbidden {
		t.Fatalf("out of scope: %v", err)
	}
	r.mu.Lock()
	r.machines[r.dev.ID].HubId = "elsewhere"
	r.mu.Unlock()
	p.scope = LinkScope{All: true}
	_, err = p.HandleRequest(context.Background(), &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
		Session: splitKey(r.skey("claude:a")), Text: "hi"}}})
	if protocol.CodeOf(err) != protocol.CodeForbidden {
		t.Fatalf("a chained machine: %v", err)
	}
}

func TestHubLinkTokenOnlyForLinks(t *testing.T) {
	r, _ := newRemote(t)
	srv := httptest.NewServer(r.Handler())
	t.Cleanup(srv.Close)
	_, file := linkToken(t, r, srv.URL, "", ownScope(r))
	token, _ := readTokenFile(file)
	header := http.Header{"Authorization": {"Bonfire " + token}}
	// Not on the HTTP API (files, app updates).
	req, _ := http.NewRequest("GET", srv.URL+"/v1/app/latest?platform=android", nil)
	req.Header = header
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a hublink token on the app API: %d", resp.StatusCode)
	}
	// Not as an app or a machine.
	for _, path := range []string{"/v1/client", "/v1/daemon"} {
		ws, _, err := websocket.Dial(context.Background(), strings.Replace(srv.URL, "http", "ws", 1)+path, &websocket.DialOptions{HTTPHeader: header})
		if err != nil {
			t.Fatal(err)
		}
		_, _, err = ws.Read(context.Background())
		if websocket.CloseStatus(err) != protocol.CloseAuth {
			t.Fatalf("%s with a hublink token: %v", path, err)
		}
	}
}

// fakeTailcatAddress is the address the fake tailcat expects.
const fakeTailcatAddress = "tcFAKEaddressForTestsOnly0123456789"

// fakeTailcat stands in for `tailcat forward <address> 0:<port>`: it
// listens on a local port and passes connections on to target.
func fakeTailcat(target string, args []string) int {
	if len(args) != 3 || args[0] != "forward" || args[1] != fakeTailcatAddress || !strings.HasPrefix(args[2], "0:") {
		fmt.Fprintln(os.Stderr, "fake tailcat: bad arguments")
		return 2
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 1
	}
	fmt.Fprintf(os.Stderr, "# 🐈 connecting to %s\n", args[1])
	fmt.Fprintf(os.Stderr, "# forwarding %s -> remote localhost:%s\n", ln.Addr(), strings.TrimPrefix(args[2], "0:"))
	for {
		c, err := ln.Accept()
		if err != nil {
			return 1
		}
		go func() {
			defer c.Close()
			up, err := net.Dial("tcp", target)
			if err != nil {
				return
			}
			defer up.Close()
			go io.Copy(up, c)
			io.Copy(c, up)
		}()
	}
}

func TestHubLinkThroughTailcat(t *testing.T) {
	r, _ := newRemote(t)
	// A self-signed remote hub, reached through the tunnel by its pin.
	srv := httptest.NewTLSServer(r.Handler())
	t.Cleanup(srv.Close)
	pin := certpin.Of(srv.Certificate().Raw)
	_, file := linkToken(t, r, srv.URL, pin, ownScope(r))
	addrFile := filepath.Join(t.TempDir(), "work.tailcat")
	os.WriteFile(addrFile, []byte(fakeTailcatAddress+"\n"), 0o600)
	t.Setenv("BONFIRE_FAKE_TAILCAT", strings.TrimPrefix(srv.URL, "https://"))

	agg := newTestHub(t)
	cfg := LinkConfig{Name: "work", Pin: pin, TokenFile: file, Tailcat: &TailcatConfig{Bin: os.Args[0], AddressFile: addrFile, Port: 8443}}
	chain(t, agg, cfg)
	key := chainedID(r.ID, r.dev.ID) + "/native/claude:a"
	waitFor(t, "session through tailcat", func() bool {
		s := agg.fleet.session(key)
		return s != nil && s.LastText == "done"
	})

	// A wrong pin is refused.
	agg2 := newTestHub(t)
	bad := cfg
	bad.Name, bad.Pin = "bad", certpin.Of([]byte("another certificate"))
	chain(t, agg2, bad)
	waitFor(t, "refused", func() bool {
		row, _ := agg2.store.Link("bad")
		return row.Status == LinkOffline && strings.Contains(row.Error, "certificate")
	})
	if row, _ := agg2.store.Link("bad"); strings.Contains(row.Error, fakeTailcatAddress) {
		t.Fatal("the tailcat address must not show")
	}
}

func TestRedactTailcat(t *testing.T) {
	if got := redactTailcat("dial tcomFwWCCcjS5nKNqAod034nWoJZW0LZq: refused"); got != "dial tc…: refused" {
		t.Fatal(got)
	}
}

// What a client of the aggregating hub starts on a chained machine runs
// in that machine's runtime environment, as it would on its own hub.
func TestHubLinkStartsGoToTheRuntime(t *testing.T) {
	lp := newLinkPair(t, ownScope)
	lp.linked(t)
	starts := make(chan *pb.StartSession, 4)
	launchers := make(chan *pb.ListLaunchers, 4)
	lp.daemon.mu.Lock()
	lp.daemon.onRequest = func(req *pb.Envelope) (*pb.Envelope, error) {
		switch m := req.GetStartSession(); {
		case m != nil:
			starts <- m
			return &pb.Envelope{Body: &pb.Envelope_SessionSummary{SessionSummary: &pb.SessionSummary{
				Ref: &pb.SessionRef{EnvId: m.EnvId, SessionId: "claude:new"},
			}}}, nil
		case req.GetListLaunchers() != nil:
			launchers <- req.GetListLaunchers()
			return &pb.Envelope{Body: &pb.Envelope_LauncherList{LauncherList: &pb.LauncherList{}}}, nil
		}
		return nil, nil
	}
	lp.daemon.mu.Unlock()
	c := lp.agg.client(t, pb.DeviceRole_DEVICE_ROLE_OWNER)
	if _, err := c.call(t, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
		MachineId: lp.machine, EnvId: "native", Launcher: "claude", Cwd: "/home/me/proj",
	}}}); err != nil {
		t.Fatal(err)
	}
	if st := <-starts; st.EnvId != "runtime" || st.MachineId != lp.remote.dev.ID {
		t.Fatalf("started at %v", st)
	}
	if _, err := c.call(t, &pb.Envelope{Body: &pb.Envelope_ListLaunchers{ListLaunchers: &pb.ListLaunchers{
		MachineId: lp.machine, EnvId: "native",
	}}}); err != nil {
		t.Fatal(err)
	}
	if l := <-launchers; l.EnvId != "runtime" {
		t.Fatalf("launchers of %v", l)
	}
	// The chained environment says which filesystem it shares.
	lp.agg.mu.Lock()
	env := lp.agg.envs[lp.machine+"/runtime"]
	lp.agg.mu.Unlock()
	if env.GetFilesEnvId() != "native" {
		t.Fatalf("chained runtime environment: %v", env)
	}
}
