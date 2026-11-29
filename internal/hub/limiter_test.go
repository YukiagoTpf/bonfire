package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/YukiagoTpf/bonfire/internal/pairing"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func limiterPair(t *testing.T, h http.Handler, ip, body string) int {
	t.Helper()
	r := httptest.NewRequest("POST", "/v1/pair", bytes.NewReader([]byte(body)))
	r.RemoteAddr = "127.0.0.1:1"
	r.Header.Set("CF-Connecting-IP", ip)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code
}

func limiterPairURL(t *testing.T, base, ip, body string) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, base+"/v1/pair", bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("CF-Connecting-IP", ip)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func limiterCodeJSON(code string) string {
	b, _ := json.Marshal(pairing.Request{Code: code, Platform: "ios"})
	return string(b)
}

// One source flooding unauthenticated/malformed pairings must not 429 everyone.
func TestLimiterMalformedFloodDoesNotLockOthers(t *testing.T) {
	th := newTestHub(t)
	th.BehindProxy("CF-Connecting-IP")
	h := th.Handler()
	for i := 0; i < failsGlobal; i++ {
		ip := "198.51.100." + strconv.Itoa(i+1)
		if status := limiterPair(t, h, ip, `{`); status != http.StatusBadRequest {
			t.Fatalf("malformed from %s: %d", ip, status)
		}
	}
	code, _ := th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "phone", time.Minute)
	if status := limiterPair(t, h, "203.0.113.20", limiterCodeJSON(code)); status != http.StatusOK {
		t.Fatalf("another address after a malformed flood: %d", status)
	}
}

// Distributed guesses still trip the global guard, but an address that
// already authenticated in this window keeps working.
func TestLimiterGuessFloodSparesRecentAuth(t *testing.T) {
	th := newTestHub(t)
	th.BehindProxy("CF-Connecting-IP")
	h := th.Handler()
	code, _ := th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "phone", time.Minute)
	if status := limiterPair(t, h, "203.0.113.20", limiterCodeJSON(code)); status != http.StatusOK {
		t.Fatalf("prior auth: %d", status)
	}
	for i := 0; i < failsGlobal; i++ {
		ip := "198.51.100." + strconv.Itoa(i+1)
		if status := limiterPair(t, h, ip, limiterCodeJSON("guess"+strconv.Itoa(i))); status != http.StatusUnauthorized {
			t.Fatalf("guess from %s: %d", ip, status)
		}
	}
	code, _ = th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "phone", time.Minute)
	if status := limiterPair(t, h, "203.0.113.20", limiterCodeJSON(code)); status != http.StatusOK {
		t.Fatalf("recently-good address under a guess flood: %d", status)
	}
	code, _ = th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "phone", time.Minute)
	if status := limiterPair(t, h, "203.0.113.30", limiterCodeJSON(code)); status != http.StatusOK {
		t.Fatalf("valid code from a new address under a guess flood: %d", status)
	}
	if status := limiterPair(t, h, "203.0.113.40", limiterCodeJSON("still-wrong")); status != http.StatusTooManyRequests {
		t.Fatalf("further guess from a new address: %d", status)
	}
}

func TestLimiterPerIPStillLocks(t *testing.T) {
	th := newTestHub(t)
	th.BehindProxy("CF-Connecting-IP")
	h := th.Handler()
	for i := 0; i < failsPerIP; i++ {
		if status := limiterPair(t, h, "198.51.100.66", limiterCodeJSON("wrong")); status != http.StatusUnauthorized {
			t.Fatalf("attempt %d: %d", i, status)
		}
	}
	if status := limiterPair(t, h, "198.51.100.66", limiterCodeJSON("wrong")); status != http.StatusTooManyRequests {
		t.Fatalf("same address after %d failures: %d", failsPerIP, status)
	}
	code, _ := th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "phone", time.Minute)
	if status := limiterPair(t, h, "203.0.113.20", limiterCodeJSON(code)); status != http.StatusOK {
		t.Fatalf("other address: %d", status)
	}
}

func limiterFloodIP(i int) string {
	return "198.51.100." + strconv.Itoa(i+1)
}

func limiterWSStatus(t *testing.T, base, path, ip, token string) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	h := http.Header{"CF-Connecting-IP": {ip}}
	if token != "" {
		h.Set("Authorization", "Bonfire "+token)
	}
	ws, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(base, "http")+path, &websocket.DialOptions{HTTPHeader: h})
	if ws != nil {
		ws.CloseNow()
	}
	if err == nil {
		return http.StatusSwitchingProtocols
	}
	if resp != nil {
		return resp.StatusCode
	}
	t.Fatalf("websocket %s: %v", path, err)
	return 0
}

func limiterTicketStatus(t *testing.T, base, ip, token, origin string) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, base+"/v1/ws-ticket", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("CF-Connecting-IP", ip)
	if token != "" {
		req.Header.Set("Authorization", "Bonfire "+token)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func limiterCONNECTStatus(t *testing.T, base, ip, token string) int {
	t.Helper()
	hdr := map[string]string{"CF-Connecting-IP": ip}
	if token != "" {
		hdr["Proxy-Authorization"] = "Bonfire " + token
	}
	code, _, conn := doCONNECT(t, base, "hspace1:443", hdr)
	conn.Close()
	return code
}

func limiterRelayHub(t *testing.T) (*testHub, *httptest.Server) {
	t.Helper()
	th := newTestHub(t)
	th.BehindProxy("CF-Connecting-IP")
	backend := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(backend.Close)
	th.addRelayForTest("hspace1", backend.Listener.Addr().String())
	th.relayDial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return net.Dial("tcp", backend.Listener.Addr().String())
	}
	srv := httptest.NewServer(th.Handler())
	t.Cleanup(srv.Close)
	return th, srv
}

func TestNoCredFloodDoesNotLockValidDevice(t *testing.T) {
	th, srv := limiterRelayHub(t)
	_, ownerTok := testDeviceToken(t, th, pb.DeviceRole_DEVICE_ROLE_OWNER)
	_, machineTok := testDeviceToken(t, th, pb.DeviceRole_DEVICE_ROLE_MACHINE)
	webCode, _ := th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "browser", time.Minute)
	_, webTok, err := th.store.RedeemPairCode(webCode, webPlatform)
	if err != nil {
		t.Fatal(err)
	}
	origin := "https://" + strings.TrimPrefix(srv.URL, "http://")
	for i := 0; i < failsGlobal; i++ {
		ip := limiterFloodIP(i)
		if status := limiterPairURL(t, srv.URL, ip, `{`); status != http.StatusBadRequest {
			t.Fatalf("malformed pair from %s: %d", ip, status)
		}
		if status := limiterWSStatus(t, srv.URL, "/v1/client", ip, ""); status != http.StatusSwitchingProtocols {
			t.Fatalf("no-token client from %s: %d", ip, status)
		}
		if status := limiterWSStatus(t, srv.URL, "/v1/daemon", ip, ""); status != http.StatusSwitchingProtocols {
			t.Fatalf("no-token daemon from %s: %d", ip, status)
		}
		if status := limiterCONNECTStatus(t, srv.URL, ip, ""); status != http.StatusProxyAuthRequired {
			t.Fatalf("no-token CONNECT from %s: %d", ip, status)
		}
		if status := limiterTicketStatus(t, srv.URL, ip, "", origin); status != http.StatusUnauthorized {
			t.Fatalf("no-token ticket from %s: %d", ip, status)
		}
	}
	good := "203.0.113.20"
	code, _ := th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "phone", time.Minute)
	if status := limiterPairURL(t, srv.URL, good, limiterCodeJSON(code)); status != http.StatusOK {
		t.Fatalf("valid pair after no-cred flood: %d", status)
	}
	if status := limiterWSStatus(t, srv.URL, "/v1/client", good, ownerTok); status != http.StatusSwitchingProtocols {
		t.Fatalf("valid client token after no-cred flood: %d", status)
	}
	if status := limiterWSStatus(t, srv.URL, "/v1/daemon", good, machineTok); status != http.StatusSwitchingProtocols {
		t.Fatalf("valid daemon token after no-cred flood: %d", status)
	}
	if status := limiterCONNECTStatus(t, srv.URL, good, ownerTok); status != http.StatusOK {
		t.Fatalf("valid CONNECT after no-cred flood: %d", status)
	}
	if status := limiterTicketStatus(t, srv.URL, good, webTok, origin); status != http.StatusOK {
		t.Fatalf("valid ws-ticket after no-cred flood: %d", status)
	}
}

func TestGuessFloodDoesNotLockValidDevice(t *testing.T) {
	th, srv := limiterRelayHub(t)
	_, ownerTok := testDeviceToken(t, th, pb.DeviceRole_DEVICE_ROLE_OWNER)
	_, machineTok := testDeviceToken(t, th, pb.DeviceRole_DEVICE_ROLE_MACHINE)
	webCode, _ := th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "browser", time.Minute)
	_, webTok, err := th.store.RedeemPairCode(webCode, webPlatform)
	if err != nil {
		t.Fatal(err)
	}
	origin := "https://" + strings.TrimPrefix(srv.URL, "http://")
	for i := 0; i < failsGlobal; i++ {
		ip := limiterFloodIP(i)
		if status := limiterPairURL(t, srv.URL, ip, limiterCodeJSON("guess"+strconv.Itoa(i))); status != http.StatusUnauthorized {
			t.Fatalf("guess from %s: %d", ip, status)
		}
	}
	good := "203.0.113.20"
	code, _ := th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "phone", time.Minute)
	if status := limiterPairURL(t, srv.URL, good, limiterCodeJSON(code)); status != http.StatusOK {
		t.Fatalf("valid pair after guess flood: %d", status)
	}
	if status := limiterWSStatus(t, srv.URL, "/v1/client", good, ownerTok); status != http.StatusSwitchingProtocols {
		t.Fatalf("valid client token after guess flood: %d", status)
	}
	if status := limiterWSStatus(t, srv.URL, "/v1/daemon", good, machineTok); status != http.StatusSwitchingProtocols {
		t.Fatalf("valid daemon token after guess flood: %d", status)
	}
	if status := limiterCONNECTStatus(t, srv.URL, good, ownerTok); status != http.StatusOK {
		t.Fatalf("valid CONNECT after guess flood: %d", status)
	}
	if status := limiterTicketStatus(t, srv.URL, good, webTok, origin); status != http.StatusOK {
		t.Fatalf("valid ws-ticket after guess flood: %d", status)
	}
	if status := limiterPairURL(t, srv.URL, "203.0.113.40", limiterCodeJSON("still-wrong")); status != http.StatusTooManyRequests {
		t.Fatalf("further guess still throttled: %d", status)
	}
}
