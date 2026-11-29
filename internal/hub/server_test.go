package hub

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/YukiagoTpf/bonfire/internal/pairing"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func pairHTTP(t *testing.T, url, code string) (*pairing.Response, int) {
	t.Helper()
	body, _ := json.Marshal(pairing.Request{Code: code, Platform: "darwin"})
	resp, err := http.Post(url+"/v1/pair", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out pairing.Response
	json.NewDecoder(resp.Body).Decode(&out)
	return &out, resp.StatusCode
}

func dialWS(t *testing.T, url, path, token string) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(url, "http")+path, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bonfire " + token}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return ws
}

// closeCode reads until the hub closes the connection.
func closeCode(ws *websocket.Conn) websocket.StatusCode {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		if _, _, err := ws.Read(ctx); err != nil {
			return websocket.CloseStatus(err)
		}
	}
}

func TestServerPairAndConnect(t *testing.T) {
	th := newTestHub(t)
	srv := httptest.NewServer(th.Handler())
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/v1/health")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != `{"ok":true}` {
		t.Fatalf("health %q", b)
	}

	code, _ := th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_MACHINE, "linux box", time.Minute)
	got, status := pairHTTP(t, srv.URL, code)
	if status != http.StatusOK || got.Role != "machine" || got.HubID != th.ID || got.Token == "" {
		t.Fatalf("pair: %d %+v", status, got)
	}
	if _, status := pairHTTP(t, srv.URL, code); status != http.StatusUnauthorized {
		t.Fatalf("reused code: %d", status)
	}

	// A machine token works on the daemon endpoint only.
	ws := dialWS(t, srv.URL, "/v1/daemon", got.Token)
	conn := protocol.NewConn(protocol.NewWebSocket(ws), &fakeDaemon{}, nil)
	runErr := make(chan error, 1)
	go func() { runErr <- conn.Run(context.Background()) }()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	reply, err := conn.Call(ctx, &pb.Envelope{Body: &pb.Envelope_DaemonHello{DaemonHello: &pb.DaemonHello{ProtocolVersion: protocol.Version}}})
	if err != nil || reply.GetDaemonWelcome().GetMachineId() != got.DeviceID {
		t.Fatalf("hello: %v %v", reply, err)
	}
	if c := closeCode(dialWS(t, srv.URL, "/v1/client", got.Token)); c != protocol.CloseAuth {
		t.Fatalf("machine token on the client endpoint: %v", c)
	}
	if c := closeCode(dialWS(t, srv.URL, "/v1/daemon", "nonsense")); c != protocol.CloseAuth {
		t.Fatalf("bad token: %v", c)
	}

	// Revoking ends the live connection and refuses new ones.
	th.store.RevokeDevice(got.DeviceID)
	th.closeRevoked()
	select {
	case err := <-runErr:
		if c := websocket.CloseStatus(err); c != protocol.CloseRevoked {
			t.Fatalf("revoked live connection: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("revoked live connection stays open")
	}
	if c := closeCode(dialWS(t, srv.URL, "/v1/daemon", got.Token)); c != protocol.CloseRevoked {
		t.Fatalf("revoked token: %v", c)
	}
}

func TestServerLimitsFailures(t *testing.T) {
	th := newTestHub(t)
	srv := httptest.NewServer(th.Handler())
	defer srv.Close()
	for i := 0; i < failsPerIP; i++ {
		if _, status := pairHTTP(t, srv.URL, "wrong"); status != http.StatusUnauthorized {
			t.Fatalf("attempt %d: %d", i, status)
		}
	}
	if _, status := pairHTTP(t, srv.URL, "wrong"); status != http.StatusTooManyRequests {
		t.Fatalf("after %d failures: %d", failsPerIP, status)
	}
	code, _ := th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "phone", time.Minute)
	if _, status := pairHTTP(t, srv.URL, code); status != http.StatusOK {
		t.Fatalf("valid code after per-IP lock: %d", status)
	}
}

func testTLSConfig(t *testing.T) *tls.Config {
	t.Helper()
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{"localhost"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, _ := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: k}}}
}

func TestServeRedirectsPlainHTTP(t *testing.T) {
	th := newTestHub(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, ln, th.Handler(), testTLSConfig(t), th.log) }()
	defer func() {
		cancel()
		<-done
	}()
	addr := ln.Addr().String()

	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	c.Write([]byte("GET /v1/health HTTP/1.1\r\nHost: hub.example.com:8443\r\n\r\n"))
	resp, err := http.ReadResponse(bufio.NewReader(c), nil)
	c.Close()
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusMovedPermanently || resp.Header.Get("Location") != "https://hub.example.com:8443/v1/health" {
		t.Fatalf("plain http: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}

	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	r, err := client.Get("https://" + addr + "/v1/health")
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusOK || r.ProtoMajor != 1 {
		t.Fatalf("https: %d %s", r.StatusCode, r.Proto)
	}
}
