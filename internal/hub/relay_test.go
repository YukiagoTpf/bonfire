package hub

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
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

func readCONNECTResponse(r *bufio.Reader) (int, http.Header, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return 0, nil, err
	}
	var proto string
	var code int
	if _, err := fmt.Sscanf(line, "%s %d", &proto, &code); err != nil {
		return 0, nil, fmt.Errorf("bad status %q", line)
	}
	hdr := make(http.Header)
	for {
		h, err := r.ReadString('\n')
		if err != nil {
			return code, hdr, err
		}
		if h == "\r\n" || h == "\n" {
			return code, hdr, nil
		}
		k, v, ok := strings.Cut(strings.TrimRight(h, "\r\n"), ":")
		if ok {
			hdr.Add(k, strings.TrimSpace(v))
		}
	}
}

type readerConn struct {
	net.Conn
	r io.Reader
}

func (c readerConn) Read(p []byte) (int, error) { return c.r.Read(p) }

func basicProxyAuth(id, token string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(id+":"+token))
}

func doCONNECT(t *testing.T, base, target string, headers map[string]string) (int, http.Header, net.Conn) {
	t.Helper()
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	c, err := net.Dial("tcp", u.Host)
	if err != nil {
		t.Fatal(err)
	}
	req := fmt.Sprintf("CONNECT %s HTTP/1.1\r\nHost: %s\r\n", target, target)
	for k, v := range headers {
		req += k + ": " + v + "\r\n"
	}
	req += "\r\n"
	if _, err := c.Write([]byte(req)); err != nil {
		c.Close()
		t.Fatal(err)
	}
	br := bufio.NewReader(c)
	code, hdr, err := readCONNECTResponse(br)
	if err != nil {
		c.Close()
		t.Fatal(err)
	}
	return code, hdr, readerConn{Conn: c, r: br}
}

func bonfireCONNECT(t *testing.T, base, target, token string) (int, http.Header, net.Conn) {
	t.Helper()
	return doCONNECT(t, base, target, map[string]string{"Proxy-Authorization": "Bonfire " + token})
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

	alias := space + ":443"
	for _, c := range []struct {
		name, target string
		headers      map[string]string
		want         int
	}{
		{"no token", alias, nil, http.StatusProxyAuthRequired},
		{"unknown token", alias, map[string]string{"Proxy-Authorization": "Bonfire not-a-token"}, http.StatusProxyAuthRequired},
		{"authorization header", alias, map[string]string{"Authorization": "Bonfire " + owner}, http.StatusProxyAuthRequired},
		{"machine", alias, map[string]string{"Proxy-Authorization": "Bonfire " + machine}, http.StatusProxyAuthRequired},
		{"hublink", alias, map[string]string{"Proxy-Authorization": "Bonfire " + hublink}, http.StatusProxyAuthRequired},
		{"revoked", alias, map[string]string{"Proxy-Authorization": "Bonfire " + revokedTok}, http.StatusProxyAuthRequired},
		{"unknown space", "hmissing:443", map[string]string{"Proxy-Authorization": "Bonfire " + owner}, http.StatusForbidden},
		{"owner", alias, map[string]string{"Proxy-Authorization": "Bonfire " + owner}, http.StatusOK},
		{"limited", alias, map[string]string{"Proxy-Authorization": "Bonfire " + limited}, http.StatusOK},
	} {
		t.Run(c.name, func(t *testing.T) {
			code, hdr, conn := doCONNECT(t, srv.URL, c.target, c.headers)
			conn.Close()
			if code != c.want {
				t.Fatalf("status %d, want %d", code, c.want)
			}
			if c.want == http.StatusProxyAuthRequired {
				got := hdr.Get("Proxy-Authenticate")
				if got != `Basic realm="bonfire-relay"` {
					t.Fatalf("Proxy-Authenticate %q", got)
				}
			}
		})
	}
}

func TestRelayAuthThrottleAndUniform407(t *testing.T) {
	th := newTestHub(t)
	srv := httptest.NewServer(th.Handler())
	t.Cleanup(srv.Close)

	owner, ownerTok := testDeviceToken(t, th, pb.DeviceRole_DEVICE_ROLE_OWNER)
	_, machineTok := testDeviceToken(t, th, pb.DeviceRole_DEVICE_ROLE_MACHINE)
	_, hublinkFile := linkToken(t, th, srv.URL, "", LinkScope{Relay: true})
	hublinkTok, err := readTokenFile(hublinkFile)
	if err != nil {
		t.Fatal(err)
	}
	revDev, revokedTok := testDeviceToken(t, th, pb.DeviceRole_DEVICE_ROLE_OWNER)
	if err := th.store.RevokeDevice(revDev.ID); err != nil {
		t.Fatal(err)
	}

	probe := func(auth string) (int, http.Header, string) {
		hdrs := map[string]string{}
		if auth != "" {
			hdrs["Proxy-Authorization"] = auth
		}
		code, hdr, conn := doCONNECT(t, srv.URL, "unknown.example.com:443", hdrs)
		defer conn.Close()
		b, _ := io.ReadAll(conn)
		return code, hdr, strings.TrimSpace(string(b))
	}

	// Uniform 407 + Basic challenge + identical body for invalid, revoked
	// (including wrong Basic username), mismatched device_id, and non-relay roles.
	var wantBody string
	for _, tc := range []struct {
		name, auth string
	}{
		{"invalid", "Bonfire not-a-token"},
		{"revoked", "Bonfire " + revokedTok},
		{"revoked_wrong_id", basicProxyAuth("wrong-id", revokedTok)},
		{"mismatched_id", basicProxyAuth("wrong-id", ownerTok)},
		{"machine", "Bonfire " + machineTok},
		{"hublink", "Bonfire " + hublinkTok},
	} {
		code, hdr, body := probe(tc.auth)
		if code != http.StatusProxyAuthRequired {
			t.Fatalf("%s: status %d, want 407 (body=%q)", tc.name, code, body)
		}
		if got := hdr.Get("Proxy-Authenticate"); got != `Basic realm="bonfire-relay"` {
			t.Fatalf("%s: Proxy-Authenticate %q", tc.name, got)
		}
		if wantBody == "" {
			wantBody = body
		} else if body != wantBody {
			t.Fatalf("%s: body %q differs from %q", tc.name, body, wantBody)
		}
	}

	// Authenticated owner targeting unconfigured space still gets 403 (not 407).
	code, _, _ := probe(basicProxyAuth(owner.ID, ownerTok))
	if code != http.StatusForbidden {
		t.Fatalf("authenticated unconfigured target: %d, want 403", code)
	}

	// Exhaust remaining per-IP failure budget via CONNECT: once >= failsPerIP, CONNECT returns 429.
	th2 := newTestHub(t)
	srv2 := httptest.NewServer(th2.Handler())
	t.Cleanup(srv2.Close)
	for i := 0; i < failsPerIP; i++ {
		c, _, conn := doCONNECT(t, srv2.URL, "any.example.com:443", map[string]string{
			"Proxy-Authorization": fmt.Sprintf("Bonfire bad-%d", i),
		})
		conn.Close()
		if c != http.StatusProxyAuthRequired {
			t.Fatalf("attempt %d: got %d, want 407", i, c)
		}
	}
	c, _, conn := doCONNECT(t, srv2.URL, "any.example.com:443", map[string]string{
		"Proxy-Authorization": "Bonfire bad-locked",
	})
	conn.Close()
	if c != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after %d bad CONNECT attempts, got %d", failsPerIP, c)
	}

	// An IP already locked out on /v1/pair is also blocked (429) on CONNECT.
	th3 := newTestHub(t)
	srv3 := httptest.NewServer(th3.Handler())
	t.Cleanup(srv3.Close)
	for i := 0; i < failsPerIP; i++ {
		resp, err := http.Post(srv3.URL+"/v1/pair", "application/json", strings.NewReader(`{"code":"bad","platform":"cli"}`))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	c, _, conn = doCONNECT(t, srv3.URL, "any.example.com:443", map[string]string{
		"Proxy-Authorization": "Bonfire bad-after-pair-lockout",
	})
	conn.Close()
	if c != http.StatusTooManyRequests {
		t.Fatalf("expected 429 on CONNECT after /v1/pair lockout, got %d", c)
	}
}

func TestRelayBasicAuth(t *testing.T) {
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
	owner, ownerTok := testDeviceToken(t, th, pb.DeviceRole_DEVICE_ROLE_OWNER)
	limited, limitedTok := testDeviceToken(t, th, pb.DeviceRole_DEVICE_ROLE_LIMITED)
	other, _ := testDeviceToken(t, th, pb.DeviceRole_DEVICE_ROLE_OWNER)
	alias := space + ":443"

	code, _, conn := doCONNECT(t, srv.URL, alias, map[string]string{
		"Proxy-Authorization": basicProxyAuth(owner.ID, ownerTok),
	})
	conn.Close()
	if code != http.StatusOK {
		t.Fatalf("owner basic %d", code)
	}
	code, _, conn = doCONNECT(t, srv.URL, alias, map[string]string{
		"Proxy-Authorization": basicProxyAuth(limited.ID, limitedTok),
	})
	conn.Close()
	if code != http.StatusOK {
		t.Fatalf("limited basic %d", code)
	}
	code, hdr, conn := doCONNECT(t, srv.URL, alias, map[string]string{
		"Proxy-Authorization": basicProxyAuth(other.ID, ownerTok),
	})
	conn.Close()
	if code != http.StatusProxyAuthRequired || hdr.Get("Proxy-Authenticate") != `Basic realm="bonfire-relay"` {
		t.Fatalf("mismatched device_id %d authenticate %q", code, hdr.Get("Proxy-Authenticate"))
	}
	code, hdr, conn = doCONNECT(t, srv.URL, alias, map[string]string{
		"Proxy-Authorization": "Basic not-base64",
	})
	conn.Close()
	if code != http.StatusProxyAuthRequired || hdr.Get("Proxy-Authenticate") != `Basic realm="bonfire-relay"` {
		t.Fatalf("bad basic %d authenticate %q", code, hdr.Get("Proxy-Authenticate"))
	}
}

func TestRelayTarget(t *testing.T) {
	th := newTestHub(t)
	space := "hspace1"
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	t.Cleanup(backend.Close)
	th.addRelayForTest(space, backend.Listener.Addr().String())
	th.mu.Lock()
	th.uplinks[0].cfg.URL = "https://work.example.com:8443"
	th.mu.Unlock()
	th.relayDial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return net.Dial("tcp", backend.Listener.Addr().String())
	}
	srv := httptest.NewServer(th.Handler())
	t.Cleanup(srv.Close)
	_, token := testDeviceToken(t, th, pb.DeviceRole_DEVICE_ROLE_OWNER)

	for _, c := range []struct {
		name, target string
		want         int
	}{
		{"configured host:port", "work.example.com:8443", http.StatusOK},
		{"host case", "WORK.EXAMPLE.COM:8443", http.StatusOK},
		{"hub_id alias", space + ":443", http.StatusOK},
		{"wrong port on configured host", "work.example.com:443", http.StatusForbidden},
		{"other host", "other.example.com:8443", http.StatusForbidden},
		{"hub_id with other port", space + ":8443", http.StatusForbidden},
		{"default port on unconfigured 443 url", "work.example.com", http.StatusForbidden},
	} {
		t.Run(c.name, func(t *testing.T) {
			code, _, conn := bonfireCONNECT(t, srv.URL, c.target, token)
			conn.Close()
			if code != c.want {
				t.Fatalf("CONNECT %s: %d, want %d", c.target, code, c.want)
			}
		})
	}

	th.mu.Lock()
	th.uplinks[0].cfg.URL = "https://work.example.com"
	th.mu.Unlock()
	code, _, conn := bonfireCONNECT(t, srv.URL, "work.example.com:443", token)
	conn.Close()
	if code != http.StatusOK {
		t.Fatalf("default port 443: %d", code)
	}
	code, _, conn = bonfireCONNECT(t, srv.URL, "work.example.com", token)
	conn.Close()
	if code != http.StatusOK {
		t.Fatalf("CONNECT without port: %d", code)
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

	code, _, conn := bonfireCONNECT(t, srv.URL, space+":443", token)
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

	code, _, conn := bonfireCONNECT(t, srv.URL, space+":443", token)
	if code != http.StatusOK {
		conn.Close()
		t.Fatalf("first CONNECT %d", code)
	}
	code2, _, conn2 := bonfireCONNECT(t, srv.URL, space+":443", token)
	conn2.Close()
	if code2 != http.StatusTooManyRequests {
		t.Fatalf("second CONNECT %d, want 429", code2)
	}
	conn.Close()
	waitFor(t, "slot free", func() bool {
		code, _, c := bonfireCONNECT(t, srv.URL, space+":443", token)
		c.Close()
		return code == http.StatusOK
	})

	code, _, idle := bonfireCONNECT(t, srv.URL, space+":443", token)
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

func startEchoListener(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, _ = io.Copy(c, c)
			}(c)
		}
	}()
	return ln.Addr().String()
}

func TestRelayClosedOnRevocationAndDrain(t *testing.T) {
	th := newTestHub(t)
	echoAddr := startEchoListener(t)
	const space = "hcomp1"
	th.addRelayForTest(space, echoAddr)
	srv := httptest.NewServer(th.Handler())
	t.Cleanup(srv.Close)

	assertEcho := func(c net.Conn, msg string) {
		t.Helper()
		c.SetDeadline(time.Now().Add(time.Second))
		defer c.SetDeadline(time.Time{})
		if _, err := c.Write([]byte(msg)); err != nil {
			t.Fatalf("write %q: %v", msg, err)
		}
		buf := make([]byte, len(msg))
		if _, err := io.ReadFull(c, buf); err != nil || string(buf) != msg {
			t.Fatalf("echo %q: got %q err=%v", msg, buf, err)
		}
	}
	assertClosed := func(label string, c net.Conn) {
		t.Helper()
		c.SetReadDeadline(time.Now().Add(time.Second))
		buf := make([]byte, 1)
		n, err := c.Read(buf)
		var ne net.Error
		if err == nil || n > 0 || (errors.As(err, &ne) && ne.Timeout()) {
			t.Fatalf("%s: expected closed tunnel, read %d bytes err=%v", label, n, err)
		}
	}

	d1, tok1 := testDeviceToken(t, th, pb.DeviceRole_DEVICE_ROLE_OWNER)
	d2, tok2 := testDeviceToken(t, th, pb.DeviceRole_DEVICE_ROLE_OWNER)
	_, tok3 := testDeviceToken(t, th, pb.DeviceRole_DEVICE_ROLE_OWNER)

	code1, _, c1 := bonfireCONNECT(t, srv.URL, space+":443", tok1)
	if code1 != http.StatusOK {
		t.Fatalf("c1 CONNECT: %d", code1)
	}
	defer c1.Close()
	code2, _, c2 := bonfireCONNECT(t, srv.URL, space+":443", tok2)
	if code2 != http.StatusOK {
		t.Fatalf("c2 CONNECT: %d", code2)
	}
	defer c2.Close()

	assertEcho(c1, "ok1\n")
	assertEcho(c2, "ok2\n")

	// 1. closeRevoked closes d1's tunnel without disturbing d2.
	if err := th.store.RevokeDevice(d1.ID); err != nil {
		t.Fatal(err)
	}
	th.closeRevoked()
	assertClosed("after closeRevoked", c1)
	assertEcho(c2, "still-ok2\n")

	// 2. closeDevice closes d2's tunnel immediately.
	th.closeDevice(d2.ID)
	assertClosed("after closeDevice", c2)

	// 3. Drain closes remaining active tunnels instead of waiting out the deadline.
	code3, _, c3 := bonfireCONNECT(t, srv.URL, space+":443", tok3)
	if code3 != http.StatusOK {
		t.Fatalf("c3 CONNECT: %d", code3)
	}
	defer c3.Close()
	assertEcho(c3, "ok3\n")

	start := time.Now()
	th.Drain(2 * time.Second)
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Drain took %v waiting for active relay tunnel", elapsed)
	}
	assertClosed("after Drain", c3)
}

func TestRelayRequiresActiveWelcomedLink(t *testing.T) {
	th := newTestHub(t)
	echoAddr := startEchoListener(t)
	srv := httptest.NewServer(th.Handler())
	t.Cleanup(srv.Close)
	_, tok := testDeviceToken(t, th, pb.DeviceRole_DEVICE_ROLE_OWNER)

	u := &uplink{
		h: th.Hub, cfg: LinkConfig{Name: "work", URL: "https://" + echoAddr, Relay: true},
		log: th.log, remoteID: "hwork1", remoteName: "work",
		welcomed: false, relayAddr: "",
		machines: map[string]*daemonConn{},
		wake:     make(chan struct{}, 1), done: make(chan struct{}),
	}
	th.mu.Lock()
	th.uplinks = append(th.uplinks, u)
	th.mu.Unlock()

	// 1. Unwelcomed direct-URL link must NOT relay (502 space unreachable).
	if code, _, conn := bonfireCONNECT(t, srv.URL, echoAddr, tok); code != http.StatusBadGateway {
		conn.Close()
		t.Fatalf("unwelcomed link host:port got %d, want 502", code)
	} else {
		conn.Close()
	}

	// 2. Once welcomed with relayAddr, CONNECT succeeds via both host:port and remoteID:443.
	th.mu.Lock()
	u.welcomed = true
	u.relayAddr = echoAddr
	th.mu.Unlock()
	for _, target := range []string{echoAddr, "hwork1:443"} {
		code, _, conn := bonfireCONNECT(t, srv.URL, target, tok)
		conn.Close()
		if code != http.StatusOK {
			t.Fatalf("active welcomed link %s got %d, want 200", target, code)
		}
	}

	// 3. Dropped in store (even before detach() runs) refuses CONNECT immediately (403).
	if err := th.store.SetLinkOff("work", true); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{echoAddr, "hwork1:443"} {
		code, _, conn := bonfireCONNECT(t, srv.URL, target, tok)
		conn.Close()
		if code != http.StatusForbidden {
			t.Fatalf("dropped link (pre-detach) %s got %d, want 403", target, code)
		}
	}

	// 4. After detach(), still refused (403) and remoteID cleared.
	if !u.detach() {
		t.Fatal("expected detach to report dropped")
	}
	for _, target := range []string{echoAddr, "hwork1:443"} {
		code, _, conn := bonfireCONNECT(t, srv.URL, target, tok)
		conn.Close()
		if code != http.StatusForbidden {
			t.Fatalf("dropped link (post-detach) %s got %d, want 403", target, code)
		}
	}

	// 5. Re-enabled in store but marked LinkRevoked refuses CONNECT (403).
	if err := th.store.SetLinkOff("work", false); err != nil {
		t.Fatal(err)
	}
	if err := th.store.SetLinkStatus("work", LinkRevoked, "revoked"); err != nil {
		t.Fatal(err)
	}
	th.mu.Lock()
	u.welcomed = true
	u.remoteID = "hwork1"
	u.relayAddr = echoAddr
	th.mu.Unlock()
	for _, target := range []string{echoAddr, "hwork1:443"} {
		code, _, conn := bonfireCONNECT(t, srv.URL, target, tok)
		conn.Close()
		if code != http.StatusForbidden {
			t.Fatalf("revoked link %s got %d, want 403", target, code)
		}
	}
}

func TestRelaySpaceQuotaCaseInsensitiveKey(t *testing.T) {
	th := newTestHub(t)
	echoAddr := startEchoListener(t)
	u := &uplink{
		h: th.Hub, cfg: LinkConfig{Name: "work", URL: "https://work.example.com:8443", Relay: true},
		log: th.log, remoteID: "", welcomed: true, relayAddr: echoAddr,
		machines: map[string]*daemonConn{},
		wake:     make(chan struct{}, 1), done: make(chan struct{}),
	}
	th.mu.Lock()
	th.uplinks = append(th.uplinks, u)
	th.mu.Unlock()
	th.relayDial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return net.Dial("tcp", echoAddr)
	}
	th.relayMaxPerDevice = 4
	th.relayMaxPerSpace = 1

	srv := httptest.NewServer(th.Handler())
	t.Cleanup(srv.Close)
	_, tok := testDeviceToken(t, th, pb.DeviceRole_DEVICE_ROLE_OWNER)

	code1, _, c1 := bonfireCONNECT(t, srv.URL, "work.example.com:8443", tok)
	if code1 != http.StatusOK {
		c1.Close()
		t.Fatalf("first CONNECT got %d, want 200", code1)
	}
	defer c1.Close()

	// Mixed-case host variants must hit the same per-space cap (429).
	for _, variant := range []string{"Work.Example.Com:8443", "WORK.EXAMPLE.COM:8443"} {
		code, _, c := bonfireCONNECT(t, srv.URL, variant, tok)
		c.Close()
		if code != http.StatusTooManyRequests {
			t.Fatalf("variant %s bypassed relayMaxPerSpace=1: got %d, want 429", variant, code)
		}
	}
	c1.Close()
	waitFor(t, "space slot released", func() bool {
		code, _, c := bonfireCONNECT(t, srv.URL, "work.example.com:8443", tok)
		c.Close()
		return code == http.StatusOK
	})

	// With validated remoteID set, host and hub_id aliases in any case share one bucket.
	th.mu.Lock()
	u.remoteID = "hwork1"
	th.mu.Unlock()
	code2, _, c2 := bonfireCONNECT(t, srv.URL, "WORK.EXAMPLE.COM:8443", tok)
	if code2 != http.StatusOK {
		c2.Close()
		t.Fatalf("first CONNECT with remoteID got %d, want 200", code2)
	}
	defer c2.Close()
	for _, alias := range []string{"hwork1:443", "HWORK1:443", "work.example.com:8443"} {
		code, _, c := bonfireCONNECT(t, srv.URL, alias, tok)
		c.Close()
		if code != http.StatusTooManyRequests {
			t.Fatalf("alias %s bypassed relayMaxPerSpace=1: got %d, want 429", alias, code)
		}
	}
}
