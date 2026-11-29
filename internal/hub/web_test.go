package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/YukiagoTpf/bonfire/internal/pairing"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// webReq sends a request as a browser would: the cookie, and an Origin
// when origin is not empty.
func webReq(t *testing.T, method, url, cookie, origin string, body io.Reader, header http.Header) (*http.Response, []byte) {
	t.Helper()
	req, _ := http.NewRequest(method, url, body)
	for k, v := range header {
		req.Header[k] = v
	}
	if cookie != "" {
		req.Header.Set("Cookie", webCookie+"="+cookie)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

func webPair(t *testing.T, url, origin, code string) (*http.Response, pairing.Response, []byte) {
	t.Helper()
	body, _ := json.Marshal(pairing.Request{Code: code, Platform: "web"})
	resp, b := webReq(t, "POST", url+"/v1/pair", "", origin, bytes.NewReader(body), http.Header{"Content-Type": {"application/json"}})
	var out pairing.Response
	json.Unmarshal(b, &out)
	return resp, out, b
}

// pairedCookie pairs a browser with a new code of role and returns its
// cookie.
func pairedCookie(t *testing.T, th *testHub, url string, role pb.DeviceRole) (string, pairing.Response) {
	t.Helper()
	code, _ := th.store.CreatePairCode(role, "browser", time.Minute)
	resp, out, b := webPair(t, url, url, code)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("web pair: %d %s", resp.StatusCode, b)
	}
	for _, c := range resp.Cookies() {
		if c.Name == webCookie {
			return c.Value, out
		}
	}
	t.Fatalf("web pair set no cookie: %v", resp.Header)
	return "", out
}

func dialWeb(ctx context.Context, url, path, cookie, origin string) (*websocket.Conn, *http.Response, error) {
	h := http.Header{}
	if cookie != "" {
		h.Set("Cookie", webCookie+"="+cookie)
	}
	if origin != "" {
		h.Set("Origin", origin)
	}
	return websocket.Dial(ctx, "ws"+strings.TrimPrefix(url, "http")+path, &websocket.DialOptions{HTTPHeader: h})
}

// webHello opens the client endpoint as a browser and says hello.
func webHello(t *testing.T, url, cookie, origin string) (*protocol.Conn, <-chan error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws, resp, err := dialWeb(ctx, url, "/v1/client", cookie, origin)
	if err != nil {
		t.Fatalf("dial: %v %v", resp, err)
	}
	conn := protocol.NewConn(protocol.NewWebSocket(ws), &fakeDaemon{}, nil)
	done := make(chan error, 1)
	go func() { done <- conn.Run(context.Background()) }()
	reply, err := conn.Call(ctx, &pb.Envelope{Body: &pb.Envelope_ClientHello{ClientHello: &pb.ClientHello{ProtocolVersion: protocol.Version, Platform: "web"}}})
	if err != nil || reply.GetWelcome() == nil {
		t.Fatalf("hello: %v %v", reply, err)
	}
	return conn, done
}

func TestWebPair(t *testing.T) {
	th := newTestHub(t)
	srv := httptest.NewServer(th.Handler())
	defer srv.Close()
	code, _ := th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "browser", time.Minute)

	// Only from the hub's own page.
	for _, origin := range []string{"", "https://evil.example.com", "null", "https" + strings.TrimPrefix(srv.URL, "http"), srv.URL + "/path"} {
		if resp, _, _ := webPair(t, srv.URL, origin, code); resp.StatusCode != http.StatusForbidden {
			t.Fatalf("origin %q: %d", origin, resp.StatusCode)
		}
	}
	resp, out, b := webPair(t, srv.URL, srv.URL, code)
	if resp.StatusCode != http.StatusOK || out.Role != "owner" || out.DeviceID == "" || out.HubID != th.ID {
		t.Fatalf("pair: %d %s", resp.StatusCode, b)
	}
	if strings.Contains(string(b), `"token"`) {
		t.Fatalf("the token is in the body: %s", b)
	}
	if resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("cache: %q", resp.Header.Get("Cache-Control"))
	}
	set := resp.Header.Get("Set-Cookie")
	for _, want := range []string{webCookie + "=", "Path=/", "Max-Age=34560000", "HttpOnly", "Secure", "SameSite=Strict"} {
		if !strings.Contains(set, want) {
			t.Fatalf("Set-Cookie %q lacks %q", set, want)
		}
	}
	if strings.Contains(set, "Domain") {
		t.Fatalf("Set-Cookie %q has a Domain", set)
	}
	devs, _ := th.store.Devices()
	if d := devs[len(devs)-1]; d.ID != out.DeviceID || d.Platform != "web" {
		t.Fatalf("device %+v", d)
	}

	// Machine and hublink codes are not for browsers, and stay usable.
	for _, role := range []pb.DeviceRole{pb.DeviceRole_DEVICE_ROLE_MACHINE, pb.DeviceRole_DEVICE_ROLE_HUBLINK} {
		code, _ := th.store.CreatePairCode(role, "x", time.Minute)
		if resp, _, b := webPair(t, srv.URL, srv.URL, code); resp.StatusCode != http.StatusForbidden || len(resp.Cookies()) != 0 {
			t.Fatalf("%v code as web: %d %s", role, resp.StatusCode, b)
		}
		if got, status := pairHTTP(t, srv.URL, code); status != http.StatusOK || got.Token == "" {
			t.Fatalf("%v code after the refusal: %d", role, status)
		}
	}
	// A limited code works.
	if _, out := pairedCookie(t, th, srv.URL, pb.DeviceRole_DEVICE_ROLE_LIMITED); out.Role != "limited" {
		t.Fatalf("limited: %+v", out)
	}
	// Others still get the token in the body, Origin or not.
	code, _ = th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "phone", time.Minute)
	if got, status := pairHTTP(t, srv.URL, code); status != http.StatusOK || got.Token == "" {
		t.Fatalf("native pair: %d %+v", status, got)
	}
}

func TestWebPairFailuresCount(t *testing.T) {
	th := newTestHub(t)
	srv := httptest.NewServer(th.Handler())
	defer srv.Close()
	code, _ := th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "browser", time.Minute)
	for i := 0; i < failsPerIP; i++ {
		if resp, _, _ := webPair(t, srv.URL, "https://evil.example.com", code); resp.StatusCode != http.StatusForbidden {
			t.Fatalf("attempt %d: %d", i, resp.StatusCode)
		}
	}
	if resp, _, _ := webPair(t, srv.URL, "https://evil.example.com", code); resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("after %d failures: %d", failsPerIP, resp.StatusCode)
	}
	if resp, _, _ := webPair(t, srv.URL, srv.URL, code); resp.StatusCode != http.StatusOK {
		t.Fatalf("valid origin after per-IP lock: %d", resp.StatusCode)
	}
}

func TestWebSocketCookie(t *testing.T) {
	th := newTestHub(t)
	srv := httptest.NewServer(th.Handler())
	defer srv.Close()
	cookie, out := pairedCookie(t, th, srv.URL, pb.DeviceRole_DEVICE_ROLE_OWNER)

	// Two tabs share the cookie and stay open side by side.
	tab1, done1 := webHello(t, srv.URL, cookie, srv.URL)
	tab2, done2 := webHello(t, srv.URL, cookie, srv.URL)
	defer tab1.Close("")
	defer tab2.Close("")
	select {
	case err := <-done1:
		t.Fatalf("the second tab closed the first: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	waitFor(t, "two connections of the browser", func() bool {
		th.mu.Lock()
		defer th.mu.Unlock()
		n := 0
		for c := range th.clients {
			if c.dev.ID == out.DeviceID {
				n++
			}
		}
		return n == 2
	})
	_ = done2

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// The upgrade must come from the hub's page.
	for _, origin := range []string{"", "https://evil.example.com", "https" + strings.TrimPrefix(srv.URL, "http")} {
		_, resp, err := dialWeb(ctx, srv.URL, "/v1/client", cookie, origin)
		if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
			t.Fatalf("origin %q: %v %v", origin, resp, err)
		}
	}
	// Not for the other endpoints, and not someone else's token.
	ws, _, err := dialWeb(ctx, srv.URL, "/v1/daemon", cookie, srv.URL)
	if err != nil || closeCode(ws) != protocol.CloseAuth {
		t.Fatalf("cookie on the daemon endpoint: %v", err)
	}
	ws, _, err = dialWeb(ctx, srv.URL, "/v1/client", "nonsense", srv.URL)
	if err != nil || closeCode(ws) != protocol.CloseAuth {
		t.Fatalf("bad cookie: %v", err)
	}
	code, _ := th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "phone", time.Minute)
	phone, _ := pairHTTP(t, srv.URL, code)
	ws, _, err = dialWeb(ctx, srv.URL, "/v1/client", phone.Token, srv.URL)
	if err != nil || closeCode(ws) != protocol.CloseAuth {
		t.Fatalf("an app's token as the cookie: %v", err)
	}
	// The header wins over the cookie, as for apps.
	h := http.Header{"Cookie": {webCookie + "=" + cookie}, "Authorization": {"Bonfire nonsense"}}
	ws, _, err = websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/v1/client", &websocket.DialOptions{HTTPHeader: h})
	if err != nil || closeCode(ws) != protocol.CloseAuth {
		t.Fatalf("bad header with a good cookie: %v", err)
	}
	// Revoked: 4410.
	th.store.RevokeDevice(out.DeviceID)
	ws, _, err = dialWeb(ctx, srv.URL, "/v1/client", cookie, srv.URL)
	if err != nil || closeCode(ws) != protocol.CloseRevoked {
		t.Fatalf("revoked cookie: %v", err)
	}
}

// Behind a proxy that passes another Host on, the configured url is the
// hub's origin; the scheme is https, which the proxy did.
func TestWebOriginBehindProxy(t *testing.T) {
	th := newTestHub(t)
	th.BehindProxy("")
	if err := th.SetAddress(Address{URL: "https://hub.example.com"}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(th.Handler())
	defer srv.Close()
	code, _ := th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "browser", time.Minute)
	if resp, _, _ := webPair(t, srv.URL, srv.URL, code); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("http origin behind a TLS proxy: %d", resp.StatusCode)
	}
	if resp, _, _ := webPair(t, srv.URL, "http://hub.example.com", code); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("the url's host over http: %d", resp.StatusCode)
	}
	resp, _, b := webPair(t, srv.URL, "https://hub.example.com:443", code)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the configured url: %d %s", resp.StatusCode, b)
	}
	cookie := resp.Cookies()[0].Value
	webHello(t, srv.URL, cookie, "https://hub.example.com")
	// The Host itself, with the proxy's scheme.
	webHello(t, srv.URL, cookie, "https"+strings.TrimPrefix(srv.URL, "http"))
}

func TestWebCookieHTTP(t *testing.T) {
	s := newAppTestServer(t)
	th := s.hub
	cookie, _ := pairedCookie(t, th, s.url, pb.DeviceRole_DEVICE_ROLE_OWNER)
	limited, _ := pairedCookie(t, th, s.url, pb.DeviceRole_DEVICE_ROLE_LIMITED)
	png := png(1)
	put := func(cookie, origin string) int {
		resp, _ := webReq(t, "PUT", s.url+"/v1/personas/claude", cookie, origin, bytes.NewReader(png), nil)
		return resp.StatusCode
	}
	get := func(cookie, origin string, h http.Header) int {
		resp, _ := webReq(t, "GET", s.url+"/v1/personas/claude", cookie, origin, nil, h)
		return resp.StatusCode
	}

	// Changes need the hub's Origin.
	if c := put(cookie, ""); c != http.StatusForbidden {
		t.Fatalf("put without Origin: %d", c)
	}
	if c := put(cookie, "https://evil.example.com"); c != http.StatusForbidden {
		t.Fatalf("put cross-origin: %d", c)
	}
	if c := put(limited, s.url); c != http.StatusForbidden {
		t.Fatalf("limited put: %d", c)
	}
	if c := put(cookie, s.url); c != http.StatusOK {
		t.Fatalf("put: %d", c)
	}
	// Reads may lack an Origin (<img>), but not carry another.
	if c := get(cookie, "", nil); c != http.StatusOK {
		t.Fatalf("get without Origin: %d", c)
	}
	if c := get(limited, s.url, http.Header{"Sec-Fetch-Site": {"same-origin"}}); c != http.StatusOK {
		t.Fatalf("get same-origin: %d", c)
	}
	if c := get(cookie, "https://evil.example.com", nil); c != http.StatusForbidden {
		t.Fatalf("get cross-origin: %d", c)
	}
	for _, site := range []string{"cross-site", "same-site"} {
		if c := get(cookie, "", http.Header{"Sec-Fetch-Site": {site}}); c != http.StatusForbidden {
			t.Fatalf("get %s: %d", site, c)
		}
	}
	// Files too.
	if resp, _ := webReq(t, "GET", s.url+"/v1/blobs/"+strings.Repeat("a", 32), cookie, "", nil, nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("blob: %d", resp.StatusCode)
	}
	if resp, _ := webReq(t, "POST", s.url+"/v1/uploads?session=m/e/s", cookie, "", strings.NewReader("x"), nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("upload without Origin: %d", resp.StatusCode)
	}
	if resp, _ := webReq(t, "POST", s.url+"/v1/uploads?session=m/e/s", cookie, s.url, strings.NewReader("x"), nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("upload: %d", resp.StatusCode)
	}
	// Only browsers' tokens work as the cookie; not on the other endpoints.
	if c := get(s.tokens[pb.DeviceRole_DEVICE_ROLE_OWNER], "", nil); c != http.StatusUnauthorized {
		t.Fatalf("an app's token as the cookie: %d", c)
	}
	if c := get(s.tokens[pb.DeviceRole_DEVICE_ROLE_MACHINE], "", nil); c != http.StatusUnauthorized {
		t.Fatalf("a machine token as the cookie: %d", c)
	}
	if resp, _ := webReq(t, "GET", s.url+"/v1/app/latest?platform=android", cookie, "", nil, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("app updates with the cookie: %d", resp.StatusCode)
	}
	// The header still works, and wins.
	if resp, _ := s.do(t, "GET", "/v1/personas/claude", s.tokens[pb.DeviceRole_DEVICE_ROLE_LIMITED], nil, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("app token: %d", resp.StatusCode)
	}
	if c := get(cookie, "", http.Header{"Authorization": {"Bonfire nonsense"}}); c != http.StatusUnauthorized {
		t.Fatalf("bad header with a good cookie: %d", c)
	}
}

func TestWebCookieFailuresCount(t *testing.T) {
	s := newAppTestServer(t)
	cookie, _ := pairedCookie(t, s.hub, s.url, pb.DeviceRole_DEVICE_ROLE_OWNER)
	for i := 0; i < failsPerIP/2; i++ {
		webReq(t, "GET", s.url+"/v1/personas/claude", fmt.Sprintf("guess%d", i), "", nil, nil)
		webReq(t, "GET", s.url+"/v1/personas/claude", cookie, "https://evil.example.com", nil, nil)
	}
	if resp, _ := webReq(t, "GET", s.url+"/v1/personas/claude", "guess-locked", "", nil, nil); resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("after %d failures: %d", failsPerIP, resp.StatusCode)
	}
	if resp, _ := webReq(t, "GET", s.url+"/v1/personas/claude", cookie, "", nil, nil); resp.StatusCode == http.StatusTooManyRequests {
		t.Fatal("valid cookie locked out after per-IP failures")
	}
}

func TestWebLogout(t *testing.T) {
	th := newTestHub(t)
	srv := httptest.NewServer(th.Handler())
	defer srv.Close()
	cookie, out := pairedCookie(t, th, srv.URL, pb.DeviceRole_DEVICE_ROLE_OWNER)
	_, done := webHello(t, srv.URL, cookie, srv.URL)
	logout := func(cookie, origin string) *http.Response {
		resp, _ := webReq(t, "POST", srv.URL+"/v1/web/logout", cookie, origin, nil, nil)
		return resp
	}

	if c := logout(cookie, "").StatusCode; c != http.StatusForbidden {
		t.Fatalf("logout without Origin: %d", c)
	}
	if c := logout(cookie, "https://evil.example.com").StatusCode; c != http.StatusForbidden {
		t.Fatalf("logout cross-origin: %d", c)
	}
	if c := logout("", srv.URL).StatusCode; c != http.StatusUnauthorized {
		t.Fatalf("logout without a cookie: %d", c)
	}
	// An app's token is not logged out this way.
	code, _ := th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "phone", time.Minute)
	phone, _ := pairHTTP(t, srv.URL, code)
	if c := logout(phone.Token, srv.URL).StatusCode; c != http.StatusUnauthorized {
		t.Fatalf("logout with an app's token: %d", c)
	}
	if d, err := th.store.DeviceByToken(phone.Token); err != nil || d == nil {
		t.Fatalf("the app is gone: %v", err)
	}

	resp := logout(cookie, srv.URL)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("logout: %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Clear-Site-Data"); got != `"cache", "storage"` {
		t.Fatalf("Clear-Site-Data %q", got)
	}
	if c := resp.Cookies(); len(c) != 1 || c[0].Name != webCookie || c[0].Value != "" || c[0].MaxAge != -1 ||
		!strings.Contains(resp.Header.Get("Set-Cookie"), "Max-Age=0") {
		t.Fatalf("cookie not cleared: %q", resp.Header.Get("Set-Cookie"))
	}
	// The open connection closes now, not at the next sweep.
	select {
	case err := <-done:
		if c := websocket.CloseStatus(err); c != protocol.CloseRevoked {
			t.Fatalf("open connection: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the open connection stays")
	}
	if _, err := th.store.DeviceByToken(cookie); err != ErrRevoked {
		t.Fatalf("not revoked: %v", err)
	}
	if _, err := th.store.DeviceByToken(phone.Token); err != nil {
		t.Fatalf("the app was revoked too: %v", err)
	}
	_ = out
	// Again: already out, the cookie is cleared all the same.
	if resp := logout(cookie, srv.URL); resp.StatusCode != http.StatusNoContent || len(resp.Cookies()) != 1 {
		t.Fatalf("second logout: %d", resp.StatusCode)
	}
}

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestWebFiles(t *testing.T) {
	if _, err := OpenWeb(t.TempDir()); err == nil {
		t.Fatal("a directory without index.html opened")
	}
	base := t.TempDir()
	dir := filepath.Join(base, "dist")
	writeFiles(t, dir, map[string]string{
		"index.html":           "<!doctype html><title>Bonfire</title>",
		"assets/index-abc.js":  "console.log(1)",
		"assets/index-abc.css": "body{}",
		"favicon.svg":          "<svg/>",
		".env":                 "SECRET=1",
		".hidden/x.js":         "secret",
		"assets/.map":          "secret",
	})
	writeFiles(t, base, map[string]string{"outside.txt": "secret"})
	links := runtime.GOOS != "windows"
	if links {
		if err := os.Symlink(filepath.Join(base, "outside.txt"), filepath.Join(dir, "out.txt")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(base, filepath.Join(dir, "up")); err != nil {
			t.Fatal(err)
		}
	}
	web, err := OpenWeb(dir)
	if err != nil {
		t.Fatal(err)
	}
	th := newTestHub(t)
	th.SetWeb(web)
	srv := httptest.NewServer(th.Handler())
	defer srv.Close()

	get := func(method, path string) (*http.Response, string) {
		t.Helper()
		resp, b := webReq(t, method, srv.URL+path, "", "", nil, nil)
		return resp, string(b)
	}
	index := "<!doctype html><title>Bonfire</title>"
	for _, path := range []string{"/", "/index.html", "/session/m/e/s", "/settings", "/assets"} {
		resp, body := get("GET", path)
		h := resp.Header
		if resp.StatusCode != http.StatusOK || body != index || h.Get("Cache-Control") != "no-cache" ||
			!strings.HasPrefix(h.Get("Content-Type"), "text/html") {
			t.Fatalf("%s: %d %q %v", path, resp.StatusCode, body, h)
		}
		if h.Get("Content-Security-Policy") != webCSP || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Referrer-Policy") != "no-referrer" {
			t.Fatalf("%s headers: %v", path, h)
		}
	}
	if !strings.Contains(webCSP, "frame-ancestors 'none'") || !strings.Contains(webCSP, "connect-src 'self' https: wss:;") ||
		!strings.Contains(webCSP, "worker-src 'none'") || !strings.Contains(webCSP, "manifest-src 'self'") {
		t.Fatalf("csp %q", webCSP)
	}
	resp, body := get("GET", "/assets/index-abc.js")
	if resp.StatusCode != http.StatusOK || body != "console.log(1)" || resp.Header.Get("Cache-Control") != "public, max-age=31536000, immutable" ||
		!strings.Contains(resp.Header.Get("Content-Type"), "javascript") {
		t.Fatalf("asset: %d %q %v", resp.StatusCode, body, resp.Header)
	}
	if resp, _ := get("HEAD", "/assets/index-abc.css"); resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/css") {
		t.Fatalf("head: %d %v", resp.StatusCode, resp.Header)
	}
	if resp, _ := get("GET", "/favicon.svg"); resp.StatusCode != http.StatusOK || resp.Header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("favicon: %d %v", resp.StatusCode, resp.Header)
	}
	// Not there, dotfiles, outside: 404, not the page.
	// ENV~1 is how Windows' short names may spell .env.
	refused := []string{"/missing.js", "/assets/missing.css", "/.env", "/.hidden/x.js", "/.hidden/route", "/assets/.map", "/%2e%2e/outside.txt",
		"/a%5c..%5c..%5coutside.txt", "/ENV~1", "/HIDDEN~1/x.js", "/assets/~map"}
	if links {
		refused = append(refused, "/out.txt", "/up/outside.txt")
	}
	for _, path := range refused {
		if resp, body := get("GET", path); resp.StatusCode != http.StatusNotFound || strings.Contains(body, "secret") || body == index {
			t.Fatalf("%s: %d %q", path, resp.StatusCode, body)
		}
	}
	// /v1 stays the API's.
	if resp, body := get("GET", "/v1/nothing"); resp.StatusCode != http.StatusNotFound || !strings.Contains(body, `"error"`) {
		t.Fatalf("/v1/nothing: %d %q", resp.StatusCode, body)
	}
	if resp, body := get("GET", "/v1/health"); resp.StatusCode != http.StatusOK || body != `{"ok":true}` {
		t.Fatalf("health: %d %q", resp.StatusCode, body)
	}
	if resp, _ := get("POST", "/v1/health"); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST health: %d", resp.StatusCode)
	}
	if resp, _ := get("POST", "/"); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST /: %d", resp.StatusCode)
	}

	// Off by default: nothing at the root.
	plain := httptest.NewServer(newTestHub(t).Handler())
	defer plain.Close()
	if resp, _ := webReq(t, "GET", plain.URL+"/", "", "", nil, nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("without web: %d", resp.StatusCode)
	}
}

func TestParseOrigin(t *testing.T) {
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{"https://hub.example.com", "https://hub.example.com:443", true},
		{"https://Hub.Example.com", "https://hub.example.com", true},
		{"http://hub.example.com", "http://hub.example.com:80", true},
		{"http://hub.example.com", "https://hub.example.com", false},
		{"https://hub.example.com:8443", "https://hub.example.com", false},
		{"https://[::1]:8443", "https://[::1]:8443", true},
	} {
		a, okA := parseOrigin(c.a)
		b, okB := parseOrigin(c.b)
		if !okA || !okB || (a == b) != c.same {
			t.Errorf("%s vs %s: %v %v %v", c.a, c.b, okA, okB, a == b)
		}
	}
	for _, bad := range []string{"", "null", "file:///x", "ftp://hub.example.com", "https://", "https://u@hub.example.com"} {
		if _, ok := parseOrigin(bad); ok {
			t.Errorf("%q parsed", bad)
		}
	}
}

// A cookie gone stale (revoked, or the hub's database restored) is
// cleared, and the page's many images do not lock the address out.
func TestWebStaleCookie(t *testing.T) {
	s := newAppTestServer(t)
	th := s.hub
	cleared := func(resp *http.Response) bool {
		for _, c := range resp.Cookies() {
			if c.Name == webCookie && c.MaxAge < 0 {
				return true
			}
		}
		return false
	}
	revoked, out := pairedCookie(t, th, s.url, pb.DeviceRole_DEVICE_ROLE_OWNER)
	th.store.RevokeDevice(out.DeviceID)
	for i := 0; i < 2*failsPerIP; i++ {
		path := "/v1/personas/claude"
		if i%2 == 1 {
			path = "/v1/blobs/" + strings.Repeat("a", 32)
		}
		resp, _ := webReq(t, "GET", s.url+path, revoked, "", nil, nil)
		if resp.StatusCode != http.StatusUnauthorized || !cleared(resp) {
			t.Fatalf("revoked cookie %d: %d %q", i, resp.StatusCode, resp.Header.Get("Set-Cookie"))
		}
	}
	// Unknown: counted once, however many images ask.
	for i := 0; i < 2*failsPerIP; i++ {
		resp, _ := webReq(t, "GET", s.url+"/v1/personas/claude", "restored-away", "", nil, nil)
		if resp.StatusCode != http.StatusUnauthorized || !cleared(resp) {
			t.Fatalf("unknown cookie %d: %d", i, resp.StatusCode)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for i := 0; i < failsPerIP; i++ {
		for _, c := range []struct {
			cookie string
			code   websocket.StatusCode
		}{{revoked, protocol.CloseRevoked}, {"restored-away", protocol.CloseAuth}} {
			ws, resp, err := dialWeb(ctx, s.url, "/v1/client", c.cookie, s.url)
			if err != nil || !cleared(resp) || closeCode(ws) != c.code {
				t.Fatalf("stale cookie on the socket: %v %v", resp, err)
			}
		}
	}
	if resp, _ := s.do(t, "GET", "/v1/personas/claude", s.tokens[pb.DeviceRole_DEVICE_ROLE_OWNER], nil, nil); resp.StatusCode == http.StatusTooManyRequests {
		t.Fatal("stale cookies locked the address out")
	}
	// Guesses still count, one each.
	for i := 0; i < failsPerIP; i++ {
		webReq(t, "GET", s.url+"/v1/personas/claude", fmt.Sprintf("guess%d", i), "", nil, nil)
	}
	if resp, _ := webReq(t, "GET", s.url+"/v1/personas/claude", "guess-locked", "", nil, nil); resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("after %d guesses: %d", failsPerIP, resp.StatusCode)
	}
	if resp, _ := s.do(t, "GET", "/v1/personas/claude", s.tokens[pb.DeviceRole_DEVICE_ROLE_OWNER], nil, nil); resp.StatusCode == http.StatusTooManyRequests {
		t.Fatal("valid token locked out after guesses")
	}
}

// Whether connections stay side by side is the device's, not what its
// hello says.
func TestWebSideBySideIsTheDevices(t *testing.T) {
	th := newTestHub(t)
	srv := httptest.NewServer(th.Handler())
	defer srv.Close()
	code, _ := th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_OWNER, "phone", time.Minute)
	phone, _ := pairHTTP(t, srv.URL, code)
	hello := func() <-chan error {
		ws := dialWS(t, srv.URL, "/v1/client", phone.Token)
		conn := protocol.NewConn(protocol.NewWebSocket(ws), &fakeDaemon{}, nil)
		done := make(chan error, 1)
		go func() { done <- conn.Run(context.Background()) }()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := conn.Call(ctx, &pb.Envelope{Body: &pb.Envelope_ClientHello{ClientHello: &pb.ClientHello{ProtocolVersion: protocol.Version, Platform: "web"}}}); err != nil {
			t.Fatal(err)
		}
		return done
	}
	first := hello()
	hello()
	select {
	case err := <-first:
		if c := websocket.CloseStatus(err); c != websocket.StatusGoingAway {
			t.Fatalf("first: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("an app saying it is a browser kept two connections")
	}
}

// Pairing again in the same browser retires the device its cookie had.
func TestWebPairAgain(t *testing.T) {
	th := newTestHub(t)
	srv := httptest.NewServer(th.Handler())
	defer srv.Close()
	old, oldOut := pairedCookie(t, th, srv.URL, pb.DeviceRole_DEVICE_ROLE_OWNER)
	_, done := webHello(t, srv.URL, old, srv.URL)
	code, _ := th.store.CreatePairCode(pb.DeviceRole_DEVICE_ROLE_LIMITED, "browser", time.Minute)
	body, _ := json.Marshal(pairing.Request{Code: code, Platform: "web"})
	resp, b := webReq(t, "POST", srv.URL+"/v1/pair", old, srv.URL, bytes.NewReader(body), http.Header{"Content-Type": {"application/json"}})
	var out pairing.Response
	json.Unmarshal(b, &out)
	if resp.StatusCode != http.StatusOK || out.DeviceID == oldOut.DeviceID || len(resp.Cookies()) != 1 {
		t.Fatalf("pair again: %d %s", resp.StatusCode, b)
	}
	if _, err := th.store.DeviceByToken(old); err != ErrRevoked {
		t.Fatalf("old device: %v", err)
	}
	if d, err := th.store.DeviceByToken(resp.Cookies()[0].Value); err != nil || d == nil || d.ID != out.DeviceID {
		t.Fatalf("new device: %v %v", d, err)
	}
	select {
	case err := <-done:
		if c := websocket.CloseStatus(err); c != protocol.CloseRevoked {
			t.Fatalf("old connection: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the old device's connection stays")
	}
	// A failed pairing leaves the cookie's device alone.
	cur := resp.Cookies()[0].Value
	body, _ = json.Marshal(pairing.Request{Code: "wrong", Platform: "web"})
	if resp, _ := webReq(t, "POST", srv.URL+"/v1/pair", cur, srv.URL, bytes.NewReader(body), nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad code: %d", resp.StatusCode)
	}
	if d, err := th.store.DeviceByToken(cur); err != nil || d == nil {
		t.Fatalf("device after a failed pairing: %v", err)
	}
}
