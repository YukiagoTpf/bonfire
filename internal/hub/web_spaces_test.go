package hub

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"

	"github.com/YukiagoTpf/bonfire/internal/pairing"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func crossOriginWebPair(t *testing.T, url, origin, code string) (*http.Response, pairing.Response, []byte) {
	t.Helper()
	return webPair(t, url, origin, code)
}

func requestWSTicket(t *testing.T, url, token, origin string) (*http.Response, string, int64, []byte) {
	t.Helper()
	h := http.Header{}
	if token != "" {
		h.Set("Authorization", "Bonfire "+token)
	}
	resp, b := webReq(t, http.MethodPost, url+"/v1/ws-ticket", "", origin, nil, h)
	var out struct {
		Ticket      string `json:"ticket"`
		ExpiresAtMs int64  `json:"expires_at_ms"`
	}
	_ = json.Unmarshal(b, &out)
	return resp, out.Ticket, out.ExpiresAtMs, b
}

func TestAllowedOriginsValidation(t *testing.T) {
	good := []string{
		"https://hub.example.com:8443",
		"https://hub.example.com",
		"https://Hub.Example.com:443",
		"https://[::1]:8443",
		"http://localhost",
		"http://localhost:5173",
		"http://LOCALHOST:80",
		"http://127.0.0.1",
		"http://127.0.0.1:8080",
		"http://127.0.0.1:80",
	}
	if err := ValidateAllowedOrigins(good); err != nil {
		t.Fatalf("valid origins rejected: %v", err)
	}
	bad := []string{
		"",
		"*",
		"https://*",
		"https://*.example.com",
		"https://*.example.com:8443",
		"null",
		"hub.example.com",
		"ftp://hub.example.com",
		"wss://hub.example.com",
		"http://hub.example.com",
		"http://hub.example.com:8443",
		"http://192.168.1.10:8443",
		"http://10.0.0.5:8080",
		"http://localhost.example.com:5173",
		"http://127.0.0.2:8080",
		"http://[::1]:5173",
		"http://localhost/app",
		"http://127.0.0.1:99999",
		"https://hub.example.com/",
		"https://hub.example.com/app",
		"https://hub.example.com?a=1",
		"https://hub.example.com#frag",
		"https://user@hub.example.com",
		"https://hub.example.com:",
		"https://hub.example.com:0443",
		"https://hub.example.com:008443",
		"http://localhost:080",
		"http://127.0.0.1:08080",
		"https://hub.example.com:99999",
		" https://hub.example.com",
		"https://hub.example.com ",
	}
	for _, o := range bad {
		if err := ValidateAllowedOrigins([]string{o}); err == nil {
			t.Errorf("accepted bad origin %q", o)
		}
	}
}

func TestWebCORSPreflightAndAllowlist(t *testing.T) {
	const allowed = "https://hub.example.com:8443"

	// Empty allowed_origins keeps today's behaviour: no CORS headers, OPTIONS is 405.
	thEmpty := newTestHub(t)
	srvEmpty := httptest.NewServer(thEmpty.Handler())
	defer srvEmpty.Close()
	resp, _ := webReq(t, http.MethodOptions, srvEmpty.URL+"/v1/pair", "", allowed, nil, http.Header{
		"Access-Control-Request-Method": {"POST"},
	})
	if resp.StatusCode != http.StatusMethodNotAllowed || resp.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("empty allowlist OPTIONS /v1/pair: %d %v", resp.StatusCode, resp.Header)
	}

	// With exact allowlist configured.
	s := newAppTestServer(t)
	if err := s.hub.SetAllowedOrigins([]string{allowed}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s.hub.Handler())
	defer srv.Close()

	// Preflight succeeds only for allowlisted exact origins on the four CORS endpoints.
	for _, ep := range []struct {
		path   string
		method string
	}{
		{"/v1/pair", "POST"},
		{"/v1/ws-ticket", "POST"},
		{"/v1/blobs/" + strings.Repeat("a", 32), "GET"},
		{"/v1/personas/fire_keeper", "GET"},
	} {
		resp, _ := webReq(t, http.MethodOptions, srv.URL+ep.path, "", allowed, nil, http.Header{
			"Access-Control-Request-Method":  {ep.method},
			"Access-Control-Request-Headers": {"authorization, content-type"},
		})
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("preflight %s: %d", ep.path, resp.StatusCode)
		}
		if got := resp.Header.Get("Access-Control-Allow-Origin"); got != allowed {
			t.Fatalf("preflight %s ACAO=%q want %q", ep.path, got, allowed)
		}
		if resp.Header.Get("Access-Control-Allow-Credentials") != "" {
			t.Fatalf("preflight %s unexpectedly sets Allow-Credentials", ep.path)
		}
		if !strings.Contains(resp.Header.Get("Access-Control-Allow-Methods"), ep.method) {
			t.Fatalf("preflight %s ACAM=%q", ep.path, resp.Header.Get("Access-Control-Allow-Methods"))
		}
		// Case-insensitive host match still returns exact requested origin.
		mixed := "https://Hub.Example.com:8443"
		resp, _ = webReq(t, http.MethodOptions, srv.URL+ep.path, "", mixed, nil, http.Header{
			"Access-Control-Request-Method": {ep.method},
		})
		if resp.StatusCode != http.StatusNoContent || resp.Header.Get("Access-Control-Allow-Origin") != mixed {
			t.Fatalf("preflight mixed case %s: %d %q", ep.path, resp.StatusCode, resp.Header.Get("Access-Control-Allow-Origin"))
		}
	}

	// Disallowed origins: scheme, port, subdomain, suffix, evil host.
	for _, bad := range []string{
		"",
		"http://hub.example.com:8443",
		"https://hub.example.com",
		"https://sub.hub.example.com:8443",
		"https://hub.example.com.evil.example:8443",
		"https://evil.example.com",
		"null",
	} {
		resp, _ := webReq(t, http.MethodOptions, srv.URL+"/v1/ws-ticket", "", bad, nil, http.Header{
			"Access-Control-Request-Method": {"POST"},
		})
		if resp.StatusCode != http.StatusForbidden || resp.Header.Get("Access-Control-Allow-Origin") != "" {
			t.Fatalf("bad origin %q preflight: %d %q", bad, resp.StatusCode, resp.Header.Get("Access-Control-Allow-Origin"))
		}
	}

	// Disallowed method on a CORS endpoint (e.g. PUT/DELETE personas are not cross-origin).
	resp, _ = webReq(t, http.MethodOptions, srv.URL+"/v1/personas/fire_keeper", "", allowed, nil, http.Header{
		"Access-Control-Request-Method": {"PUT"},
	})
	if resp.StatusCode == http.StatusNoContent || resp.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("PUT persona preflight should be rejected: %d %v", resp.StatusCode, resp.Header)
	}

	// Non-CORS endpoints never get CORS headers even from allowlisted origins.
	for _, path := range []string{"/v1/health", "/v1/app/latest?platform=android"} {
		resp, _ := webReq(t, http.MethodGet, srv.URL+path, "", allowed, nil, nil)
		if resp.Header.Get("Access-Control-Allow-Origin") != "" {
			t.Fatalf("%s unexpectedly got ACAO=%q", path, resp.Header.Get("Access-Control-Allow-Origin"))
		}
	}
	for _, path := range []string{"/v1/health", "/v1/web/logout", "/v1/uploads"} {
		resp, _ := webReq(t, http.MethodOptions, srv.URL+path, "", allowed, nil, http.Header{
			"Access-Control-Request-Method": {"POST"},
		})
		if resp.Header.Get("Access-Control-Allow-Origin") != "" {
			t.Fatalf("OPTIONS %s unexpectedly got ACAO", path)
		}
	}
}

func TestWebCrossOriginPairAndMedia(t *testing.T) {
	const allowed = "https://hub.example.com:8443"
	s := newAppTestServer(t)
	th := s.hub
	if err := th.SetAllowedOrigins([]string{allowed}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(th.Handler())
	defer srv.Close()

	// Seed a persona image and a blob.
	blobs, err := OpenBlobs(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	th.SetBlobs(blobs)
	if _, err := th.putPersona("fire_keeper", "image/png", png(1)); err != nil {
		t.Fatal(err)
	}
	meta, err := th.blobs.Put("pic.png", "image/png", bytes.NewReader(png(1)), 1<<20, "")
	if err != nil {
		t.Fatal(err)
	}

	// Cross-origin web pairing succeeds for owner and limited, returning token in JSON and setting NO cookie.
	for _, role := range []pb.DeviceRole{pb.DeviceRole_DEVICE_ROLE_OWNER, pb.DeviceRole_DEVICE_ROLE_LIMITED} {
		code, _ := th.store.CreatePairCode(role, "work-browser", time.Minute)
		resp, out, b := crossOriginWebPair(t, srv.URL, allowed, code)
		if resp.StatusCode != http.StatusOK || out.Token == "" || out.DeviceID == "" {
			t.Fatalf("cross-origin pair %v: %d %s", role, resp.StatusCode, b)
		}
		if len(resp.Cookies()) != 0 {
			t.Fatalf("cross-origin pair must not set cookies: %v", resp.Cookies())
		}
		if resp.Header.Get("Access-Control-Allow-Origin") != allowed || resp.Header.Get("Access-Control-Allow-Credentials") != "" {
			t.Fatalf("cross-origin pair CORS headers: %v", resp.Header)
		}
		if resp.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("Cache-Control: %q", resp.Header.Get("Cache-Control"))
		}

		// Cross-origin blob and persona GET with Authorization: Bonfire <token> work with CORS headers.
		for _, path := range []string{"/v1/blobs/" + meta.ID, "/v1/personas/fire_keeper"} {
			r, body := webReq(t, http.MethodGet, srv.URL+path, "", allowed, nil, http.Header{
				"Authorization": {"Bonfire " + out.Token},
			})
			if r.StatusCode != http.StatusOK || len(body) == 0 {
				t.Fatalf("GET %s cross-origin: %d", path, r.StatusCode)
			}
			if r.Header.Get("Access-Control-Allow-Origin") != allowed || r.Header.Get("Access-Control-Allow-Credentials") != "" {
				t.Fatalf("GET %s CORS headers: %v", path, r.Header)
			}
		}
	}

	// Machine and hublink codes remain refused for cross-origin web pairing (and unused).
	for _, role := range []pb.DeviceRole{pb.DeviceRole_DEVICE_ROLE_MACHINE, pb.DeviceRole_DEVICE_ROLE_HUBLINK} {
		code, _ := th.store.CreatePairCode(role, "x", time.Minute)
		resp, _, _ := crossOriginWebPair(t, srv.URL, allowed, code)
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("cross-origin pair %v: %d", role, resp.StatusCode)
		}
		// Attempting non-web platform from cross-origin browser is also refused.
		body, _ := json.Marshal(pairing.Request{Code: code, Platform: "darwin"})
		resp, _ = webReq(t, http.MethodPost, srv.URL+"/v1/pair", "", allowed, bytes.NewReader(body), http.Header{"Content-Type": {"application/json"}})
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("cross-origin non-web platform %v: %d", role, resp.StatusCode)
		}
		// Code was never burned.
		if got, status := pairHTTP(t, srv.URL, code); status != http.StatusOK || got.Token == "" {
			t.Fatalf("code burned after cross-origin refusal: %d", status)
		}
	}

	// Non-allowlisted origin cannot pair cross-origin.
	code, _ := th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "evil", time.Minute)
	resp, _, _ := crossOriginWebPair(t, srv.URL, "https://evil.example.com", code)
	if resp.StatusCode != http.StatusForbidden || resp.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("evil origin pair: %d %v", resp.StatusCode, resp.Header)
	}
}

func TestPairRejectsUntrustedOriginForAllPlatforms(t *testing.T) {
	for _, tc := range []struct {
		name    string
		allowed []string
	}{
		{"with_allowlist", []string{"https://hub.example.com:8443"}},
		{"empty_allowlist", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			th := newTestHub(t)
			if len(tc.allowed) > 0 {
				if err := th.SetAllowedOrigins(tc.allowed); err != nil {
					t.Fatal(err)
				}
			}
			srv := httptest.NewServer(th.Handler())
			t.Cleanup(srv.Close)

			for _, role := range []pb.DeviceRole{
				pb.DeviceRole_DEVICE_ROLE_MACHINE,
				pb.DeviceRole_DEVICE_ROLE_HUBLINK,
				pb.DeviceRole_DEVICE_ROLE_OWNER,
			} {
				code, err := th.store.CreatePairCode(role, "target", time.Minute)
				if err != nil {
					t.Fatal(err)
				}
				for _, attempt := range []struct{ origin, platform string }{
					{"https://evil.example.com", "cli"},
					{"https://evil.example.com", "desktop"},
					{"null", "darwin"},
				} {
					body, _ := json.Marshal(pairing.Request{Code: code, Platform: attempt.platform})
					req, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/pair", bytes.NewReader(body))
					req.Header.Set("Content-Type", "text/plain")
					req.Header.Set("Origin", attempt.origin)
					resp, err := http.DefaultClient.Do(req)
					if err != nil {
						t.Fatal(err)
					}
					resp.Body.Close()
					if resp.StatusCode != http.StatusForbidden {
						t.Fatalf("role=%v origin=%q platform=%q: status %d, want 403", role, attempt.origin, attempt.platform, resp.StatusCode)
					}
					if resp.Header.Get("Access-Control-Allow-Origin") != "" {
						t.Fatalf("unexpected ACAO on untrusted origin %q", attempt.origin)
					}
				}
				// Verify the pairing code was never consumed.
				if _, _, err := th.store.RedeemPairCode(code, "linux"); err != nil {
					t.Fatalf("role=%v code was consumed by rejected untrusted origin: %v", role, err)
				}
			}
		})
	}
}

func newTicketTestServer(t *testing.T, allowed []string) (*testHub, *httptest.Server, func(time.Duration), func(pb.DeviceRole, string) pairing.Response) {
	t.Helper()
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	var nowMu sync.Mutex
	th := newTestHub(t)
	th.now = func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		nowMu.Lock()
		now = now.Add(d)
		nowMu.Unlock()
	}
	if len(allowed) > 0 {
		if err := th.SetAllowedOrigins(allowed); err != nil {
			t.Fatal(err)
		}
	}
	srv := httptest.NewServer(th.Handler())
	t.Cleanup(srv.Close)
	pairCross := func(role pb.DeviceRole, name string) pairing.Response {
		t.Helper()
		orig := srv.URL
		if len(allowed) > 0 {
			orig = allowed[0]
		}
		code, _ := th.store.CreatePairCode(role, name, time.Minute)
		resp, out, b := crossOriginWebPair(t, srv.URL, orig, code)
		if resp.StatusCode != http.StatusOK || out.Token == "" {
			t.Fatalf("pairCross: %d %s", resp.StatusCode, b)
		}
		return out
	}
	return th, srv, advance, pairCross
}

func TestWebSocketTicket(t *testing.T) {
	const (
		allowed1 = "https://hub.example.com:8443"
		allowed2 = "https://other.example.com:8443"
	)

	t.Run("mint_and_origin", func(t *testing.T) {
		th, srv, _, pairCross := newTicketTestServer(t, []string{allowed1, allowed2})
		devA := pairCross(pb.DeviceRole_DEVICE_ROLE_OWNER, "web-owner")
		codeNative, _ := th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "phone", time.Minute)
		nativeDev, _ := pairHTTP(t, srv.URL, codeNative)
		codeMachine, _ := th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_MACHINE, "box", time.Minute)
		machineDev, _ := pairHTTP(t, srv.URL, codeMachine)
		codeHublink, _ := th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_HUBLINK, "link", time.Minute)
		hublinkDev, _ := pairHTTP(t, srv.URL, codeHublink)

		// Only owner/limited web devices via Authorization header may mint a ticket.
		cookie, _ := pairedCookie(t, th, srv.URL, pb.DeviceRole_DEVICE_ROLE_OWNER)
		if resp, _ := webReq(t, http.MethodPost, srv.URL+"/v1/ws-ticket", cookie, srv.URL, nil, nil); resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("cookie on /v1/ws-ticket: %d", resp.StatusCode)
		}
		for _, tok := range []string{nativeDev.Token, machineDev.Token} {
			resp, _, _, _ := requestWSTicket(t, srv.URL, tok, allowed1)
			if resp.StatusCode != http.StatusForbidden {
				t.Fatalf("non-web/non-client token on /v1/ws-ticket: %d", resp.StatusCode)
			}
		}
		if resp, _, _, _ := requestWSTicket(t, srv.URL, hublinkDev.Token, allowed1); resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("hublink token on /v1/ws-ticket: %d", resp.StatusCode)
		}
		// Non-allowlisted Origin refused on /v1/ws-ticket.
		if resp, _, _, _ := requestWSTicket(t, srv.URL, devA.Token, "https://evil.example.com"); resp.StatusCode != http.StatusForbidden {
			t.Fatalf("evil origin on /v1/ws-ticket: %d", resp.StatusCode)
		}

		// Mint ticket for devA from allowed1.
		resp, tk, expMs, b := requestWSTicket(t, srv.URL, devA.Token, allowed1)
		if resp.StatusCode != http.StatusOK || tk == "" || expMs != th.now().Add(30*time.Second).UnixMilli() {
			t.Fatalf("mint ticket: %d %s", resp.StatusCode, b)
		}
		if resp.Header.Get("Access-Control-Allow-Origin") != allowed1 || resp.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("ticket headers: %v", resp.Header)
		}

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		// Origin rejected when not allowlisted, missing, or different from the minting origin.
		for _, badOrigin := range []string{"", "https://evil.example.com", allowed2} {
			_, r, err := dialWeb(ctx, srv.URL, "/v1/client?ticket="+tk, "", badOrigin)
			if err == nil || r == nil || r.StatusCode != http.StatusForbidden {
				t.Fatalf("ticket with origin %q: %v %v", badOrigin, r, err)
			}
		}
		// Cookie auth is still rejected from an allowlisted cross-origin (allowlist is ticket-only).
		if _, r, err := dialWeb(ctx, srv.URL, "/v1/client", cookie, allowed1); err == nil || r == nil || r.StatusCode != http.StatusForbidden {
			t.Fatalf("cookie cross-origin to allowlisted origin must be rejected: %v %v", r, err)
		}

		// Valid ticket upgrades and authenticates as devA (even if a stray same-site cookie is present).
		ws, r, err := dialWeb(ctx, srv.URL, "/v1/client?ticket="+tk, cookie, allowed1)
		if err != nil {
			t.Fatalf("dial with valid ticket: %v %v", r, err)
		}
		conn := protocol.NewConn(protocol.NewWebSocket(ws), &fakeDaemon{}, nil)
		go conn.Run(context.Background())
		reply, err := conn.Call(ctx, &pb.Envelope{Body: &pb.Envelope_ClientHello{ClientHello: &pb.ClientHello{
			ProtocolVersion: protocol.Version, Platform: "web", DeviceId: devA.DeviceID,
		}}})
		if err != nil || reply.GetWelcome().GetDeviceId() != devA.DeviceID || reply.GetWelcome().GetRole() != pb.DeviceRole_DEVICE_ROLE_OWNER {
			t.Fatalf("hello with ticket: %v %v", reply, err)
		}
		conn.Close("")
	})

	t.Run("single_use_and_expiry", func(t *testing.T) {
		_, srv, advance, pairCross := newTicketTestServer(t, []string{allowed1})
		devB := pairCross(pb.DeviceRole_DEVICE_ROLE_LIMITED, "web-limited")
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		// Single use: second dial with same ticket closes with CloseAuth (4401).
		_, tkOnce, _, _ := requestWSTicket(t, srv.URL, devB.Token, allowed1)
		ws, _, err := dialWeb(ctx, srv.URL, "/v1/client?ticket="+tkOnce, "", allowed1)
		if err != nil {
			t.Fatalf("first use: %v", err)
		}
		ws.CloseNow()
		ws, _, err = dialWeb(ctx, srv.URL, "/v1/client?ticket="+tkOnce, "", allowed1)
		if err != nil || closeCode(ws) != protocol.CloseAuth {
			t.Fatalf("reused ticket: err=%v", err)
		}

		// Expiry: works at +29s, fails at +31s.
		_, tkOk, _, _ := requestWSTicket(t, srv.URL, devB.Token, allowed1)
		_, tkExpired, _, _ := requestWSTicket(t, srv.URL, devB.Token, allowed1)
		advance(29 * time.Second)
		ws, _, err = dialWeb(ctx, srv.URL, "/v1/client?ticket="+tkOk, "", allowed1)
		if err != nil {
			t.Fatalf("ticket at +29s: %v", err)
		}
		ws.CloseNow()
		advance(2 * time.Second) // now +31s
		ws, _, err = dialWeb(ctx, srv.URL, "/v1/client?ticket="+tkExpired, "", allowed1)
		if err != nil || closeCode(ws) != protocol.CloseAuth {
			t.Fatalf("expired ticket: err=%v", err)
		}

		// Bounded per-device cap: issuing more than wsTicketMaxPerDevice evicts the oldest.
		var oldest string
		for i := 0; i < wsTicketMaxPerDevice+2; i++ {
			_, tk, _, _ := requestWSTicket(t, srv.URL, devB.Token, allowed1)
			if i == 0 {
				oldest = tk
			}
		}
		ws, _, err = dialWeb(ctx, srv.URL, "/v1/client?ticket="+oldest, "", allowed1)
		if err != nil || closeCode(ws) != protocol.CloseAuth {
			t.Fatalf("evicted oldest ticket still worked: err=%v", err)
		}
	})

	t.Run("wrong_device_and_revoked", func(t *testing.T) {
		th, srv, _, pairCross := newTicketTestServer(t, []string{allowed1})
		devA := pairCross(pb.DeviceRole_DEVICE_ROLE_OWNER, "web-owner")
		devB := pairCross(pb.DeviceRole_DEVICE_ROLE_LIMITED, "web-limited")
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		// 1. Ticket combined with another device's Authorization header -> CloseAuth.
		_, tkWrongAuth, _, _ := requestWSTicket(t, srv.URL, devA.Token, allowed1)
		ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/v1/client?ticket="+tkWrongAuth, &websocket.DialOptions{
			HTTPHeader: http.Header{"Origin": {allowed1}, "Authorization": {"Bonfire " + devB.Token}},
		})
		if err != nil || closeCode(ws) != protocol.CloseAuth {
			t.Fatalf("ticket with wrong device Authorization: err=%v", err)
		}
		// 2. ClientHello claiming a different device_id -> rejected & closed with CloseAuth.
		_, tkWrongHello, _, _ := requestWSTicket(t, srv.URL, devA.Token, allowed1)
		ws, _, err = dialWeb(ctx, srv.URL, "/v1/client?ticket="+tkWrongHello, "", allowed1)
		if err != nil {
			t.Fatalf("dial for wrong-hello check: %v", err)
		}
		wrongConn := protocol.NewConn(protocol.NewWebSocket(ws), &fakeDaemon{}, nil)
		wrongDone := make(chan error, 1)
		go func() { wrongDone <- wrongConn.Run(context.Background()) }()
		if _, err := wrongConn.Call(ctx, &pb.Envelope{Body: &pb.Envelope_ClientHello{ClientHello: &pb.ClientHello{
			ProtocolVersion: protocol.Version, Platform: "web", DeviceId: devB.DeviceID,
		}}}); err == nil {
			t.Fatal("ClientHello with wrong device_id succeeded")
		}
		select {
		case err := <-wrongDone:
			if c := websocket.CloseStatus(err); c != protocol.CloseAuth {
				t.Fatalf("wrong device hello close code: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("wrong device hello connection stayed open")
		}
		// 3. Ticket on /v1/daemon -> rejected cross-origin (403) and ignored same-origin (CloseAuth).
		_, tkDaemon, _, _ := requestWSTicket(t, srv.URL, devA.Token, allowed1)
		if _, r, err := dialWeb(ctx, srv.URL, "/v1/daemon?ticket="+tkDaemon, "", allowed1); err == nil || r == nil || r.StatusCode != http.StatusForbidden {
			t.Fatalf("cross-origin ticket on /v1/daemon: %v %v", r, err)
		}
		ws, _, err = dialWeb(ctx, srv.URL, "/v1/daemon?ticket="+tkDaemon, "", srv.URL)
		if err != nil || closeCode(ws) != protocol.CloseAuth {
			t.Fatalf("same-origin ticket on /v1/daemon: err=%v", err)
		}
		// 4. Raw device token passed as ?ticket= is never accepted.
		ws, _, err = dialWeb(ctx, srv.URL, "/v1/client?ticket="+devA.Token, "", allowed1)
		if err != nil || closeCode(ws) != protocol.CloseAuth {
			t.Fatalf("raw device token in ?ticket=: err=%v", err)
		}
		// 5. Revoked device after minting ticket -> CloseRevoked (4410).
		_, tkRevoked, _, _ := requestWSTicket(t, srv.URL, devB.Token, allowed1)
		if err := th.store.RevokeDevice(devB.DeviceID); err != nil {
			t.Fatal(err)
		}
		ws, _, err = dialWeb(ctx, srv.URL, "/v1/client?ticket="+tkRevoked, "", allowed1)
		if err != nil || closeCode(ws) != protocol.CloseRevoked {
			t.Fatalf("revoked device ticket: err=%v", err)
		}
		if resp, _, _, _ := requestWSTicket(t, srv.URL, devB.Token, allowed1); resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("revoked device mint ticket: %d", resp.StatusCode)
		}
	})

	t.Run("origin_rejected_without_allowlist", func(t *testing.T) {
		thNoAllow := newTestHub(t)
		srvNoAllow := httptest.NewServer(thNoAllow.Handler())
		defer srvNoAllow.Close()
		cNoAllow, _ := thNoAllow.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "w", time.Minute)
		sameResp, _, _ := webPair(t, srvNoAllow.URL, srvNoAllow.URL, cNoAllow)
		sameCookie := sameResp.Cookies()[0].Value
		_, tkNoAllow, _, _ := requestWSTicket(t, srvNoAllow.URL, sameCookie, srvNoAllow.URL)
		if tkNoAllow == "" {
			t.Fatal("same-origin web device should mint ticket via Authorization")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, r, err := dialWeb(ctx, srvNoAllow.URL, "/v1/client?ticket="+tkNoAllow, "", allowed1); err == nil || r == nil || r.StatusCode != http.StatusForbidden {
			t.Fatalf("cross-origin ticket without allowlist: %v %v", r, err)
		}
	})
}

func TestWebSocketTicketScrubbedFromLogs(t *testing.T) {
	const allowed = "https://hub.example.com:8443"
	var logBuf bytes.Buffer
	var logMu sync.Mutex
	lw := &lockedWriter{mu: &logMu, buf: &logBuf}
	s, err := OpenStore(t.TempDir() + "/hub.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	logger := slog.New(slog.NewTextHandler(lw, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h, err := New(s, logger)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.SetAllowedOrigins([]string{allowed}); err != nil {
		t.Fatal(err)
	}

	// Simulate an outer HTTP access-log middleware that records URL and RequestURI after ServeHTTP.
	var accessBuf bytes.Buffer
	inner := h.Handler()
	wrapped := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		inner.ServeHTTP(w, r)
		logMu.Lock()
		accessBuf.WriteString(r.Method + " " + r.URL.RequestURI() + " raw=" + r.RequestURI + "\n")
		logMu.Unlock()
	})
	srv := httptest.NewServer(wrapped)
	defer srv.Close()

	code, _ := s.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "web", time.Minute)
	_, out, _ := crossOriginWebPair(t, srv.URL, allowed, code)
	_, tk, _, _ := requestWSTicket(t, srv.URL, out.Token, allowed)
	if tk == "" {
		t.Fatal("empty ticket")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// 1. Valid connect + close.
	ws, _, err := dialWeb(ctx, srv.URL, "/v1/client?ticket="+tk, "", allowed)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	ws.CloseNow()
	// 2. Reused ticket.
	ws, _, _ = dialWeb(ctx, srv.URL, "/v1/client?ticket="+tk, "", allowed)
	if ws != nil {
		closeCode(ws)
	}
	// 3. Rejected origin.
	_, _, _ = dialWeb(ctx, srv.URL, "/v1/client?ticket="+tk, "", "https://evil.example.com")

	// 4. Plain HTTP -> HTTPS redirect must not leak ticket in Location either.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	rctx, rcancel := context.WithCancel(context.Background())
	rdone := make(chan error, 1)
	go func() { rdone <- Serve(rctx, ln, wrapped, testTLSConfig(t), logger) }()
	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	c.Write([]byte("GET /v1/client?ticket=" + tk + " HTTP/1.1\r\nHost: work.example.com:8443\r\n\r\n"))
	resp, err := http.ReadResponse(bufio.NewReader(c), nil)
	c.Close()
	rcancel()
	<-rdone
	if err != nil {
		t.Fatal(err)
	}
	if loc := resp.Header.Get("Location"); strings.Contains(loc, tk) {
		t.Fatalf("redirect Location leaked ticket: %q", loc)
	}

	logMu.Lock()
	hubLogs := logBuf.String()
	accessLogs := accessBuf.String()
	logMu.Unlock()

	if strings.Contains(hubLogs, tk) {
		t.Fatalf("hub debug logs leaked ticket:\n%s", hubLogs)
	}
	if strings.Contains(accessLogs, tk) {
		t.Fatalf("access logs leaked ticket:\n%s", accessLogs)
	}
	if !strings.Contains(accessLogs, "ticket=REDACTED") {
		t.Fatalf("expected ticket=REDACTED in access logs, got:\n%s", accessLogs)
	}
}

func TestWebSocketTicketEncodedScrubAndDuplicates(t *testing.T) {
	const allowed = "https://hub.example.com:8443"
	var logBuf, accessBuf bytes.Buffer
	var logMu sync.Mutex
	lw := &lockedWriter{mu: &logMu, buf: &logBuf}
	s, err := OpenStore(t.TempDir() + "/hub.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	logger := slog.New(slog.NewTextHandler(lw, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h, err := New(s, logger)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.SetAllowedOrigins([]string{allowed}); err != nil {
		t.Fatal(err)
	}
	inner := h.Handler()
	wrapped := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		inner.ServeHTTP(w, r)
		logMu.Lock()
		accessBuf.WriteString(r.Method + " " + r.URL.RequestURI() + " raw=" + r.RequestURI + "\n")
		logMu.Unlock()
	})
	srv := httptest.NewServer(wrapped)
	t.Cleanup(srv.Close)

	code, _ := s.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "web", time.Minute)
	_, out, _ := crossOriginWebPair(t, srv.URL, allowed, code)

	mint := func() string {
		t.Helper()
		_, tk, _, _ := requestWSTicket(t, srv.URL, out.Token, allowed)
		if tk == "" {
			t.Fatal("empty ticket")
		}
		return tk
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. Percent-encoded ?x=ticket&%74icket=<tk> must scrub live ticket from logs and access URI.
	tk1 := mint()
	if ws, _, err := dialWeb(ctx, srv.URL, "/v1/client?x=ticket&%74icket="+tk1, "", allowed); err == nil {
		ws.CloseNow()
	}

	// 2. Standalone ?%74icket=<tk> (no literal "ticket") must scrub in logs AND HTTPS redirect.
	tk2 := mint()
	if ws, _, err := dialWeb(ctx, srv.URL, "/v1/client?%74icket="+tk2, "", allowed); err == nil {
		ws.CloseNow()
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://work.example.com:8443/v1/client?%74icket="+tk2+"&foo=1", nil)
	redirectHTTPS(rec, req)
	if loc := rec.Header().Get("Location"); strings.Contains(loc, tk2) || !strings.Contains(loc, "REDACTED") {
		t.Fatalf("redirect Location leaked or failed to scrub encoded ticket: %q", loc)
	}

	// 3. Duplicate ticket params in any encoding, casing, or separator must be rejected (CloseAuth) AND scrubbed.
	tkDup1, tkDup2, tkDup3, tkDup4 := mint(), mint(), mint(), mint()
	for _, tc := range []struct {
		name, query, secret string
	}{
		{"plain_plus_encoded", "ticket=" + tkDup1 + "&%74icket=other1", tkDup1},
		{"two_encoded_cases", "%74icket=" + tkDup2 + "&%54icket=other2", tkDup2},
		{"upper_plus_lower", "Ticket=" + tkDup3 + "&ticket=" + tkDup3, tkDup3},
		{"semicolon_plus_encoded", "ticket=" + tkDup4 + ";%74icket=other4", tkDup4},
	} {
		ws, _, err := dialWeb(ctx, srv.URL, "/v1/client?"+tc.query, "", allowed)
		if err != nil {
			t.Fatalf("%s: dial failed: %v", tc.name, err)
		}
		if got := closeCode(ws); got != protocol.CloseAuth {
			t.Fatalf("%s: close code %v, want CloseAuth (4401)", tc.name, got)
		}
	}

	logMu.Lock()
	hubLogs := logBuf.String()
	accessLogs := accessBuf.String()
	logMu.Unlock()
	for _, secret := range []string{tk1, tk2, tkDup1, tkDup2, tkDup3, tkDup4, "other1", "other2", "other4"} {
		if strings.Contains(hubLogs, secret) {
			t.Fatalf("hub debug log leaked %q:\n%s", secret, hubLogs)
		}
		if strings.Contains(accessLogs, secret) {
			t.Fatalf("access log leaked %q:\n%s", secret, accessLogs)
		}
	}
}

func TestDebugRequestLogScrubsURLSecrets(t *testing.T) {
	logs := &syncBuf{}
	th := newTestHub(t)
	th.log = slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	srv := httptest.NewServer(th.Handler())
	t.Cleanup(srv.Close)

	const (
		installCode = "SECRET-INSTALL-CODE-98765"
		iosTicket   = "SECRET-IOS-TICKET-54321"
		wsTicket    = "SECRET-WS-TICKET-11111"
		wsEncTicket = "SECRET-WS-ENC-TICKET-22222"
	)
	for _, path := range []string{
		"/v1/health",
		"/v1/install/" + installCode,
		"/v1/install/" + installCode + ".ps1",
		"/v1/install/" + installCode + "/bonfire/linux-amd64",
		"/v1/install/" + installCode + "/holder/linux-amd64",
		"/v1/app/ios/42/manifest.plist?t=" + iosTicket,
		"/v1/app/ios/42/package?t=" + iosTicket,
		"/v1/client?ticket=" + wsTicket,
		"/v1/client?%74icket=" + wsEncTicket,
	} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		resp.Body.Close()
	}

	out := logs.String()
	for _, secret := range []string{installCode, iosTicket, wsTicket, wsEncTicket} {
		if strings.Contains(out, secret) {
			t.Fatalf("debug log leaked URL secret %q:\n%s", secret, out)
		}
	}
	if !strings.Contains(out, "/v1/health") {
		t.Fatalf("expected non-secret path /v1/health in debug log:\n%s", out)
	}
}

func TestWebSocketTicketRequiresOrigin(t *testing.T) {
	const allowed = "https://hub.example.com:8443"
	for _, tc := range []struct {
		name    string
		allowed []string
	}{
		{"with_allowlist", []string{allowed}},
		{"empty_allowlist", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			th, srv, _, _ := newTicketTestServer(t, tc.allowed)
			code, err := th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "web-owner", time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			_, tok, err := th.store.RedeemPairCode(code, webPlatform)
			if err != nil {
				t.Fatal(err)
			}

			// Missing Origin header must be refused (403) and mint no ticket.
			resp, tk, _, _ := requestWSTicket(t, srv.URL, tok, "")
			if resp.StatusCode != http.StatusForbidden || tk != "" {
				t.Fatalf("missing Origin on /v1/ws-ticket: status=%d ticket=%q, want 403 and empty", resp.StatusCode, tk)
			}
			// Origin: null must also be refused (403).
			resp, tk, _, _ = requestWSTicket(t, srv.URL, tok, "null")
			if resp.StatusCode != http.StatusForbidden || tk != "" {
				t.Fatalf("Origin: null on /v1/ws-ticket: status=%d ticket=%q, want 403 and empty", resp.StatusCode, tk)
			}
			// Own origin still mints a ticket.
			resp, tk, _, _ = requestWSTicket(t, srv.URL, tok, srv.URL)
			if resp.StatusCode != http.StatusOK || tk == "" {
				t.Fatalf("own Origin on /v1/ws-ticket: status=%d ticket=%q, want 200", resp.StatusCode, tk)
			}
		})
	}
}

func TestHardeningL5(t *testing.T) {
	// 1. Synchronous reject on ClientHello device mismatch: a follow-up ClientHello
	// with the right device_id sent immediately must NEVER receive Welcome.
	t.Run("sync_reject_client_hello_device_mismatch", func(t *testing.T) {
		const allowed = "https://hub.example.com:8443"
		_, srv, _, pairCross := newTicketTestServer(t, []string{allowed})
		devA := pairCross(pb.DeviceRole_DEVICE_ROLE_OWNER, "web-a")
		devB := pairCross(pb.DeviceRole_DEVICE_ROLE_OWNER, "web-b")
		_, tk, _, _ := requestWSTicket(t, srv.URL, devA.Token, allowed)

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		ws, _, err := dialWeb(ctx, srv.URL, "/v1/client?ticket="+tk, "", allowed)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		conn := protocol.NewConn(protocol.NewWebSocket(ws), &fakeDaemon{}, nil)
		done := make(chan error, 1)
		go func() { done <- conn.Run(context.Background()) }()

		if _, err := conn.Call(ctx, &pb.Envelope{Body: &pb.Envelope_ClientHello{ClientHello: &pb.ClientHello{
			ProtocolVersion: protocol.Version, Platform: "web", DeviceId: devB.DeviceID,
		}}}); err == nil {
			t.Fatal("mismatched ClientHello succeeded")
		}
		// Immediately try a valid ClientHello before any delayed timer could fire.
		if reply, err := conn.Call(ctx, &pb.Envelope{Body: &pb.Envelope_ClientHello{ClientHello: &pb.ClientHello{
			ProtocolVersion: protocol.Version, Platform: "web", DeviceId: devA.DeviceID,
		}}}); err == nil && reply.GetWelcome() != nil {
			t.Fatalf("follow-up ClientHello succeeded after device mismatch: %v", reply.GetWelcome())
		}
		select {
		case err := <-done:
			if c := websocket.CloseStatus(err); c != protocol.CloseAuth {
				t.Fatalf("close code %v, want CloseAuth (4401)", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("connection did not close")
		}
	})

	// 2. Leading-zero ports rejected in both parseExactOrigin and parseOrigin.
	t.Run("reject_leading_zero_ports", func(t *testing.T) {
		for _, bad := range []string{
			"https://hub.example.com:0443",
			"https://hub.example.com:008443",
			"http://localhost:080",
			"http://127.0.0.1:08080",
		} {
			if _, ok := parseExactOrigin(bad); ok {
				t.Fatalf("parseExactOrigin accepted leading-zero port %q", bad)
			}
			if _, ok := parseOrigin(bad); ok {
				t.Fatalf("parseOrigin accepted leading-zero port %q", bad)
			}
		}
	})

	// 3. Pairing req.Platform sanitized with logText + length cap in store and logs.
	t.Run("pair_platform_sanitized_and_capped", func(t *testing.T) {
		logs := &syncBuf{}
		th := newTestHub(t)
		th.log = slog.New(slog.NewTextHandler(logs, nil))
		srv := httptest.NewServer(th.Handler())
		t.Cleanup(srv.Close)

		code, err := th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "dev", time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		huge := strings.Repeat("p", 500) + "\xff\xfe"
		body, _ := json.Marshal(pairing.Request{Code: code, Platform: huge})
		resp, err := http.Post(srv.URL+"/v1/pair", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("pair status %d", resp.StatusCode)
		}
		var out pairing.Response
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		dev, err := th.store.DeviceByID(out.DeviceID)
		if err != nil || dev == nil {
			t.Fatalf("DeviceByID: %v %v", dev, err)
		}
		if !utf8.ValidString(dev.Platform) || utf8.RuneCountInString(dev.Platform) > 64 {
			t.Fatalf("stored platform not valid/capped: len=%d runes=%d valid=%v",
				len(dev.Platform), utf8.RuneCountInString(dev.Platform), utf8.ValidString(dev.Platform))
		}
		if strings.Contains(logs.String(), strings.Repeat("p", 100)) {
			t.Fatalf("log wrote uncapped platform:\n%s", logs.String())
		}
	})
}

type lockedWriter struct {
	mu  *sync.Mutex
	buf *bytes.Buffer
}

func (w *lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}
