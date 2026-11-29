package hub

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func (h *Hub) addRelayForTest(hubID, addr string) {
	u := &uplink{
		h: h, cfg: LinkConfig{Name: "work", Relay: true},
		log: h.log, remoteID: hubID, remoteName: "work",
		welcomed: true, relayAddr: addr,
		machines: map[string]*daemonConn{},
		wake:     make(chan struct{}, 1), done: make(chan struct{}),
	}
	h.mu.Lock()
	h.uplinks = append(h.uplinks, u)
	h.mu.Unlock()
}

func testDeviceToken(t *testing.T, h *testHub, role pb.DeviceRole) (*Device, string) {
	t.Helper()
	code, err := h.store.CreatePairCode(role, role.String(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	dev, token, err := h.store.RedeemPairCode(code, "test")
	if err != nil {
		t.Fatal(err)
	}
	return dev, token
}

func readCONNECTResponse(r *bufio.Reader) (int, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return 0, err
	}
	var proto string
	var code int
	if _, err := fmt.Sscanf(line, "%s %d", &proto, &code); err != nil {
		return 0, fmt.Errorf("bad status %q", line)
	}
	for {
		h, err := r.ReadString('\n')
		if err != nil {
			return code, err
		}
		if h == "\r\n" || h == "\n" {
			return code, nil
		}
	}
}

type readerConn struct {
	net.Conn
	r io.Reader
}

func (c readerConn) Read(p []byte) (int, error) { return c.r.Read(p) }

func doCONNECT(t *testing.T, base, hubID, header, token string) (int, net.Conn) {
	t.Helper()
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	c, err := net.Dial("tcp", u.Host)
	if err != nil {
		t.Fatal(err)
	}
	req := fmt.Sprintf("CONNECT %s:443 HTTP/1.1\r\nHost: %s:443\r\n", hubID, hubID)
	if token != "" {
		name := header
		if name == "" {
			name = "Proxy-Authorization"
		}
		req += name + ": Bonfire " + token + "\r\n"
	}
	req += "\r\n"
	if _, err := c.Write([]byte(req)); err != nil {
		c.Close()
		t.Fatal(err)
	}
	br := bufio.NewReader(c)
	code, err := readCONNECTResponse(br)
	if err != nil {
		c.Close()
		t.Fatal(err)
	}
	return code, readerConn{Conn: c, r: br}
}

func TestRelayAuth(t *testing.T) {
	th := newTestHub(t)
	space := "hspace1"
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	t.Cleanup(backend.Close)
	th.addRelayForTest(space, backend.Listener.Addr().String())
	th.relayDial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return net.Dial("tcp", backend.Listener.Addr().String())
	}
	srv := httptest.NewServer(th.Handler())
	t.Cleanup(srv.Close)

	_, owner := testDeviceToken(t, th, pb.DeviceRole_DEVICE_ROLE_OWNER)
	_, limited := testDeviceToken(t, th, pb.DeviceRole_DEVICE_ROLE_LIMITED)
	_, machine := testDeviceToken(t, th, pb.DeviceRole_DEVICE_ROLE_MACHINE)
	_, hublinkFile := linkToken(t, th, srv.URL, "", LinkScope{Relay: true})
	hublink, err := readTokenFile(hublinkFile)
	if err != nil {
		t.Fatal(err)
	}
	revoked, revokedTok := testDeviceToken(t, th, pb.DeviceRole_DEVICE_ROLE_OWNER)
	if err := th.store.RevokeDevice(revoked.ID); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		name, header, token, target string
		want                        int
	}{
		{"no token", "", "", space, http.StatusProxyAuthRequired},
		{"unknown token", "Proxy-Authorization", "not-a-token", space, http.StatusProxyAuthRequired},
		{"authorization header", "Authorization", owner, space, http.StatusProxyAuthRequired},
		{"machine", "Proxy-Authorization", machine, space, http.StatusForbidden},
		{"hublink", "Proxy-Authorization", hublink, space, http.StatusForbidden},
		{"revoked", "Proxy-Authorization", revokedTok, space, http.StatusForbidden},
		{"unknown space", "Proxy-Authorization", owner, "hmissing", http.StatusNotFound},
		{"owner", "Proxy-Authorization", owner, space, http.StatusOK},
		{"limited", "Proxy-Authorization", limited, space, http.StatusOK},
	} {
		t.Run(c.name, func(t *testing.T) {
			code, conn := doCONNECT(t, srv.URL, c.target, c.header, c.token)
			conn.Close()
			if code != c.want {
				t.Fatalf("status %d, want %d", code, c.want)
			}
		})
	}
}

func TestRelayCopyTLS(t *testing.T) {
	logs := &syncBuf{}
	th := newTestHub(t)
	th.log = slog.New(slog.NewTextHandler(logs, nil))
	payload := "secret-payload-not-for-logs"
	backend := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/plain")
		w.Write([]byte("echo:" + string(b)))
	}))
	t.Cleanup(backend.Close)
	space := "hspace1"
	th.addRelayForTest(space, backend.Listener.Addr().String())
	th.relayDial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return net.Dial("tcp", backend.Listener.Addr().String())
	}
	dev, token := testDeviceToken(t, th, pb.DeviceRole_DEVICE_ROLE_OWNER)
	srv := httptest.NewServer(th.Handler())
	t.Cleanup(srv.Close)

	code, conn := doCONNECT(t, srv.URL, space, "", token)
	if code != http.StatusOK {
		conn.Close()
		t.Fatalf("CONNECT %d", code)
	}
	tlsConn := tls.Client(conn, &tls.Config{InsecureSkipVerify: true})
	req, _ := http.NewRequest("POST", "https://space.example/echo", strings.NewReader(payload))
	if err := req.Write(tlsConn); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(tlsConn), req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	tlsConn.Close()
	if string(body) != "echo:"+payload {
		t.Fatalf("tunneled body %q", body)
	}
	waitFor(t, "relay log", func() bool { return strings.Contains(logs.String(), "relay closed") })
	out := logs.String()
	if strings.Contains(out, payload) {
		t.Fatalf("log leaked content:\n%s", out)
	}
	for _, want := range []string{"msg=\"relay closed\"", "device=" + dev.ID, "space=" + space, "bytes=", "duration="} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %s:\n%s", want, out)
		}
	}
}

func TestRelayLimitsAndIdle(t *testing.T) {
	th := newTestHub(t)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
	}))
	t.Cleanup(backend.Close)
	space := "hspace1"
	th.addRelayForTest(space, backend.Listener.Addr().String())
	th.relayDial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return net.Dial("tcp", backend.Listener.Addr().String())
	}
	_, token := testDeviceToken(t, th, pb.DeviceRole_DEVICE_ROLE_OWNER)
	srv := httptest.NewServer(th.Handler())
	t.Cleanup(srv.Close)

	th.relayMaxPerDevice, th.relayMaxPerSpace, th.relayIdle = 1, 1, 80*time.Millisecond

	code, conn := doCONNECT(t, srv.URL, space, "", token)
	if code != http.StatusOK {
		conn.Close()
		t.Fatalf("first CONNECT %d", code)
	}
	code2, conn2 := doCONNECT(t, srv.URL, space, "", token)
	conn2.Close()
	if code2 != http.StatusTooManyRequests {
		t.Fatalf("second CONNECT %d, want 429", code2)
	}
	conn.Close()
	waitFor(t, "slot free", func() bool {
		code, c := doCONNECT(t, srv.URL, space, "", token)
		c.Close()
		return code == http.StatusOK
	})

	code, idle := doCONNECT(t, srv.URL, space, "", token)
	if code != http.StatusOK {
		idle.Close()
		t.Fatalf("idle CONNECT %d", code)
	}
	idle.SetReadDeadline(time.Now().Add(time.Second))
	buf := make([]byte, 8)
	_, err := idle.Read(buf)
	if err == nil {
		t.Fatal("idle tunnel stayed open")
	}
	idle.Close()
}

func TestByteRate(t *testing.T) {
	b := &byteRate{n: 10_000}
	start := time.Now()
	b.take(25_000)
	if time.Since(start) < time.Second {
		t.Fatal("rate limiter did not wait")
	}
}

func TestLinkScopeRelay(t *testing.T) {
	sc := LinkScope{Relay: true}
	if sc.Machine("m1") || sc.Env("m1", "native") {
		t.Fatal("relay scope must reach no environments")
	}
	back, err := ParseLinkScope(sc.String())
	if err != nil || !back.Relay {
		t.Fatalf("parsed %+v %v", back, err)
	}
	r, _ := newRemote(t)
	p := &linkPeer{h: r.Hub, scope: LinkScope{Relay: true}, dev: &Device{ID: "l1", Role: pb.DeviceRole_DEVICE_ROLE_OWNER}}
	p.welcomed.Store(true)
	_, err = p.HandleRequest(context.Background(), &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
		Session: splitKey(r.skey("claude:a")), Text: "hi"}}})
	if protocol.CodeOf(err) != protocol.CodeForbidden {
		t.Fatalf("relay HandleRequest: %v", err)
	}
}
