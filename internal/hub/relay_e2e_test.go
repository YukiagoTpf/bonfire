package hub

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/YukiagoTpf/bonfire/internal/certpin"
	"github.com/YukiagoTpf/bonfire/internal/certs"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// TestRelayE2E drives the spaces relay with two real TLS hubs: no relayDial
// override, no addRelayForTest. CONNECT is hand-written over tls.Dial because
// net/http.Transport uses one TLSClientConfig for both the HTTPS proxy and
// the inner target, so it cannot pin each certificate separately.
func TestRelayE2E(t *testing.T) {
	old := attentionDebounce
	attentionDebounce = 20 * time.Millisecond
	t.Cleanup(func() { attentionDebounce = old })

	const marker = "e2e-relay-marker-9c4e1d2a"

	personalLogs, companyLogs := &syncBuf{}, &syncBuf{}
	personal := newTestHub(t)
	company := newTestHub(t)
	personal.log = slog.New(slog.NewTextHandler(personalLogs, nil))
	company.log = slog.New(slog.NewTextHandler(companyLogs, nil))
	personal.Name = "personal"
	company.Name = "company"
	if personal.relayDial != nil || company.relayDial != nil {
		t.Fatal("relayDial override would fake the path")
	}

	inner := &innerCapture{}
	companyAddr, companyURL, companyPin := serveTLS(t, company.Hub, inner.Wrap(company.Handler()))
	personalAddr, _, personalPin := serveTLS(t, personal.Hub, personal.Handler())

	desktopCode, err := company.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "Desktop", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	companyOwner, companyTok, err := company.store.RedeemPairCode(desktopCode, "desktop")
	if err != nil {
		t.Fatal(err)
	}
	personalOwner, personalTok := testDeviceToken(t, personal, pb.DeviceRole_DEVICE_ROLE_OWNER)

	// Company needs someone who can answer so a card stays pending
	// (interactionOpened hands back when canAnswerLocked is false).
	company.clientWith(t, pb.DeviceRole_DEVICE_ROLE_OWNER, nil)
	ctx, cancel := context.WithCancel(context.Background())
	pusherDone := make(chan struct{})
	go func() {
		company.runPusher(ctx)
		close(pusherDone)
	}()
	t.Cleanup(func() { cancel(); <-pusherDone })
	waitFor(t, "company pusher without phone credentials", func() bool {
		company.mu.Lock()
		defer company.mu.Unlock()
		return len(company.Hub.fleet) == 2
	})
	d := company.connect(t)
	d.send(t, sessionsReport(&pb.DaemonSession{
		SessionId: "claude:a", Agent: "claude", Title: "fix the bug",
		PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_IDLE,
	}))

	fs := &fakeSender{gone: map[string]bool{}}
	personal.SetPushSender(pb.PushPlatform_PUSH_PLATFORM_FCM, fs)
	code, err := personal.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "Fold", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	phone, _, err := personal.store.RedeemPairCode(code, "android")
	if err != nil {
		t.Fatal(err)
	}
	if err := personal.registerPush(phone, &pb.RegisterPush{Platform: pb.PushPlatform_PUSH_PLATFORM_FCM, Token: "tok", Prefs: &pb.PushPrefs{}}); err != nil {
		t.Fatal(err)
	}

	_, tokenFile := linkToken(t, company, companyURL, companyPin, LinkScope{Relay: true})
	chain(t, personal, LinkConfig{
		Name: "work", URL: companyURL, Pin: companyPin, TokenFile: tokenFile, Relay: true,
	})
	waitFor(t, "relay link connected", func() bool {
		row, _ := personal.store.Link("work")
		return row.Status == LinkConnected && row.RemoteID == company.ID
	})

	c, welcome := personal.clientWith(t, pb.DeviceRole_DEVICE_ROLE_OWNER, func(h *pb.ClientHello) {
		h.Capabilities = []string{protocol.CapSpaces}
	})
	if !protocol.HasCap(welcome.Capabilities, protocol.CapSpaces) {
		t.Fatalf("Welcome missing spaces: %v", welcome.Capabilities)
	}
	if _, err := c.call(t, subscribe("fleet", 0, "")); err != nil {
		t.Fatal(err)
	}
	snap := c.take(t, 1)[0].GetFleetUpdate()
	if snap == nil || !snap.Full {
		t.Fatalf("fleet snapshot %v", snap)
	}
	if len(snap.Spaces) != 1 || snap.Spaces[0].HubId != company.ID ||
		!snap.Spaces[0].Relay || !snap.Spaces[0].Reachable || snap.Spaces[0].Waiting != 0 {
		t.Fatalf("spaces %+v", snap.Spaces)
	}

	// Negative: unconfigured target, then bad proxy credentials.
	code403, _, conn403 := tlsCONNECT(t, personalAddr, personalPin, "127.0.0.1:1", map[string]string{
		"Proxy-Authorization": basicProxyAuth(personalOwner.ID, personalTok),
	})
	conn403.Close()
	if code403 != http.StatusForbidden {
		t.Fatalf("unconfigured CONNECT %d, want 403", code403)
	}
	code407, hdr407, conn407 := tlsCONNECT(t, personalAddr, personalPin, companyAddr, map[string]string{
		"Proxy-Authorization": basicProxyAuth(personalOwner.ID, "not-the-token"),
	})
	conn407.Close()
	if code407 != http.StatusProxyAuthRequired || hdr407.Get("Proxy-Authenticate") != `Basic realm="bonfire-relay"` {
		t.Fatalf("bad Basic %d authenticate %q", code407, hdr407.Get("Proxy-Authenticate"))
	}

	tunClient, tunWelcome, closeTunnel := dialCompanyThroughRelay(t, personalAddr, personalPin, companyAddr, companyPin,
		personalOwner.ID, personalTok, companyOwner.ID, companyTok, marker)
	if tunWelcome.HubId != company.ID {
		t.Fatalf("tunneled Welcome hub_id %q, want %q", tunWelcome.HubId, company.ID)
	}
	if tunWelcome.DeviceId != companyOwner.ID {
		t.Fatalf("tunneled Welcome device_id %q, want %q", tunWelcome.DeviceId, companyOwner.ID)
	}
	if !protocol.HasCap(tunWelcome.Capabilities, protocol.CapDesktopNotify) {
		t.Fatal("company did not negotiate desktop notifications")
	}
	reportDesktopPushState(t, tunClient, &pb.DesktopNotifyState{Unlocked: true, Ready: true})
	openQuestion(d, t, "q1")
	waitFor(t, "desktop notification inside company tunnel", func() bool {
		tunClient.mu.Lock()
		defer tunClient.mu.Unlock()
		for _, ev := range tunClient.evs {
			if n := ev.GetDesktopNotification(); n != nil {
				return n.Kind == "needs_you" && n.Text == "Pick a color" && sessionKey(n.Session) == company.skey("claude:a")
			}
		}
		return false
	})
	closeTunnel()

	waitFor(t, "relay closed log", func() bool { return strings.Contains(personalLogs.String(), "relay closed") })
	plog, clog, dump := personalLogs.String(), companyLogs.String(), inner.String()
	if !strings.Contains(clog, marker) {
		t.Fatalf("company never saw inner ClientHello marker:\n%s", clog)
	}
	if strings.Contains(plog, marker) {
		t.Fatalf("personal logs leaked inner ClientHello:\n%s", plog)
	}
	if strings.Contains(plog, companyTok) {
		t.Fatalf("personal logs leaked company token:\n%s", plog)
	}
	if strings.Contains(dump, personalTok) || strings.Contains(clog, personalTok) {
		t.Fatalf("personal token travelled inside the tunnel:\ncompany headers:\n%s\ncompany logs:\n%s", dump, clog)
	}
	if !strings.Contains(dump, companyTok) {
		t.Fatalf("company token missing from inner request:\n%s", dump)
	}

	waitFor(t, "waiting count", func() bool {
		row, _ := personal.store.Link("work")
		return row.Waiting == 1
	})
	waitFor(t, "space push", func() bool { return len(fs.kinds()) >= 1 })
	m := fs.last()
	if d := m.Data; d["kind"] != "space_waiting" || d["hub"] != company.ID ||
		d["text"] != "有 1 件事要你回答" || d["link"] != "bonfire://space/"+company.ID ||
		strings.Contains(d["text"], "Pick a color") || m.CollapseKey != "space:"+company.ID {
		t.Fatalf("space push %+v", m)
	}
	if strings.Contains(m.Data["title"], "fix the bug") || strings.Contains(m.Data["text"], "fix the bug") {
		t.Fatal("push carried session content")
	}
	waitFor(t, "fleet waiting", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		for i := len(c.evs) - 1; i >= 0; i-- {
			for _, sp := range c.evs[i].GetFleetUpdate().GetSpaces() {
				if sp.HubId == company.ID && sp.Waiting == 1 && sp.Relay {
					return true
				}
			}
		}
		return false
	})
}

func serveTLS(t *testing.T, h *Hub, handler http.Handler) (addr, url, pin string) {
	t.Helper()
	self := &certs.Self{Hosts: []string{"127.0.0.1"}, Dir: t.TempDir()}
	if err := self.Ensure(); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = Serve(ctx, ln, handler, &tls.Config{GetCertificate: self.GetCertificate}, h.log)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	addr = ln.Addr().String()
	pin = self.Pin()
	url = "https://" + addr
	cli := certpin.Client(pin)
	waitFor(t, "https "+url, func() bool {
		resp, err := cli.Get(url + "/v1/health")
		if err != nil {
			return false
		}
		resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	})
	return addr, url, pin
}

func tlsCONNECT(t *testing.T, proxyAddr, proxyPin, target string, headers map[string]string) (int, http.Header, net.Conn) {
	t.Helper()
	d := &net.Dialer{Timeout: 5 * time.Second}
	raw, err := tls.DialWithDialer(d, "tcp", proxyAddr, certpin.TLSConfig(proxyPin))
	if err != nil {
		t.Fatal(err)
	}
	if err := raw.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	req := fmt.Sprintf("CONNECT %s HTTP/1.1\r\nHost: %s\r\n", target, target)
	for k, v := range headers {
		req += k + ": " + v + "\r\n"
	}
	req += "\r\n"
	if _, err := raw.Write([]byte(req)); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	br := bufio.NewReader(raw)
	code, hdr, err := readCONNECTResponse(br)
	if err != nil {
		raw.Close()
		t.Fatal(err)
	}
	_ = raw.SetDeadline(time.Time{})
	return code, hdr, readerConn{Conn: raw, r: br}
}

func dialCompanyThroughRelay(t *testing.T, proxyAddr, proxyPin, companyAddr, companyPin, personalID, personalTok, companyID, companyTok, marker string) (*fakeClient, *pb.Welcome, func()) {
	t.Helper()
	code, _, tun := tlsCONNECT(t, proxyAddr, proxyPin, companyAddr, map[string]string{
		"Proxy-Authorization": basicProxyAuth(personalID, personalTok),
	})
	if code != http.StatusOK {
		tun.Close()
		t.Fatalf("CONNECT %d", code)
	}
	cfg := certpin.TLSConfig(companyPin)
	cfg.NextProtos = []string{"http/1.1"}
	inner := tls.Client(tun, cfg)
	if err := inner.Handshake(); err != nil {
		tun.Close()
		t.Fatalf("inner TLS: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	ws, _, err := websocket.Dial(ctx, "wss://"+companyAddr+"/v1/client", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bonfire " + companyTok}},
		HTTPClient: &http.Client{Transport: &http.Transport{
			DialTLSContext: func(context.Context, string, string) (net.Conn, error) {
				return inner, nil
			},
			DisableKeepAlives: true,
			ForceAttemptHTTP2: false,
		}},
	})
	if err != nil {
		cancel()
		inner.Close()
		t.Fatalf("inner websocket: %v", err)
	}

	f := &fakeClient{gone: make(chan struct{})}
	f.conn = protocol.NewConn(protocol.NewWebSocket(ws), f, nil)
	go func() {
		_ = f.conn.Run(ctx)
		close(f.gone)
	}()
	closeTunnel := sync.OnceFunc(func() {
		_ = f.conn.Close("bye")
		cancel()
		<-f.gone
		inner.Close()
	})
	t.Cleanup(closeTunnel)
	reply, err := f.call(t, &pb.Envelope{Body: &pb.Envelope_ClientHello{ClientHello: &pb.ClientHello{
		ProtocolVersion: protocol.Version,
		AppVersion:      marker,
		Platform:        "desktop",
		DeviceId:        companyID,
		Capabilities:    []string{protocol.CapDesktopNotify},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	w := reply.GetWelcome()
	if w == nil {
		t.Fatal("no Welcome")
	}
	return f, w, closeTunnel
}

// innerCapture records decrypted HTTP headers the company hub sees, including
// the tunneled /v1/client upgrade (personal's proxy credentials must not appear).
type innerCapture struct {
	mu   sync.Mutex
	dump strings.Builder
}

func (c *innerCapture) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b strings.Builder
		fmt.Fprintf(&b, "%s %s\n", r.Method, r.URL.RequestURI())
		for k, vs := range r.Header {
			for _, v := range vs {
				fmt.Fprintf(&b, "%s: %s\n", k, v)
			}
		}
		b.WriteByte('\n')
		c.mu.Lock()
		c.dump.WriteString(b.String())
		c.mu.Unlock()
		next.ServeHTTP(w, r)
	})
}

func (c *innerCapture) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.dump.String()
}
