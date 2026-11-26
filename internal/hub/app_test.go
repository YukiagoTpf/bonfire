package hub

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/dist/disttest"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// appTestServer is a hub with releases and a token per role.
type appTestServer struct {
	hub    *testHub
	url    string
	dir    string
	tokens map[pb.DeviceRole]string
	clock  *clock
}

func newAppTestServer(t *testing.T) *appTestServer {
	t.Helper()
	th := newTestHub(t)
	dir := t.TempDir()
	rel, err := OpenReleases(dir)
	if err != nil {
		t.Fatal(err)
	}
	th.SetReleases(rel)
	srv := httptest.NewServer(th.Handler())
	t.Cleanup(srv.Close)
	s := &appTestServer{hub: th, url: srv.URL, dir: dir, tokens: map[pb.DeviceRole]string{}, clock: th.clock}
	for _, role := range []pb.DeviceRole{pb.DeviceRole_DEVICE_ROLE_OWNER, pb.DeviceRole_DEVICE_ROLE_LIMITED, pb.DeviceRole_DEVICE_ROLE_MACHINE} {
		code, _ := th.store.CreatePairCode(role, role.String(), time.Minute)
		_, token, err := th.store.RedeemPairCode(code, "test")
		if err != nil {
			t.Fatal(err)
		}
		s.tokens[role] = token
	}
	return s
}

func (s *appTestServer) do(t *testing.T, method, path, token string, body io.Reader, header http.Header) (*http.Response, []byte) {
	t.Helper()
	req, _ := http.NewRequest(method, s.url+path, body)
	for k, v := range header {
		req.Header[k] = v
	}
	if token != "" {
		req.Header.Set("Authorization", "Bonfire "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

func (s *appTestServer) publish(t *testing.T, token string, meta map[string]any, pkg []byte) (int, []byte) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mj, _ := json.Marshal(meta)
	mw.WriteField("meta", string(mj))
	fw, _ := mw.CreateFormFile("package", "app.apk")
	fw.Write(pkg)
	mw.Close()
	resp, b := s.do(t, "POST", "/v1/app/releases", token, &buf, http.Header{"Content-Type": {mw.FormDataContentType()}})
	return resp.StatusCode, b
}

func TestAppReleases(t *testing.T) {
	s := newAppTestServer(t)
	owner := s.tokens[pb.DeviceRole_DEVICE_ROLE_OWNER]
	limited := s.tokens[pb.DeviceRole_DEVICE_ROLE_LIMITED]

	if resp, _ := s.do(t, "GET", "/v1/app/latest?platform=android", "", nil, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("latest without a token: %d", resp.StatusCode)
	}
	if resp, _ := s.do(t, "GET", "/v1/app/latest?platform=android", owner, nil, nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("latest before any release: %d", resp.StatusCode)
	}
	if resp, _ := s.do(t, "GET", "/v1/app/latest?platform=windows", owner, nil, nil); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("latest for an unknown platform: %d", resp.StatusCode)
	}

	pkg := bytes.Repeat([]byte("apk!"), 10_000)
	meta := map[string]any{"platform": "android", "build": 10, "version": "0.1.0", "commit": "abc1234", "notes": "first\n"}
	if code, _ := s.publish(t, limited, meta, pkg); code != http.StatusForbidden {
		t.Fatalf("limited device published: %d", code)
	}
	code, b := s.publish(t, owner, meta, pkg)
	if code != http.StatusCreated {
		t.Fatalf("publish: %d %s", code, b)
	}
	sum := sha256.Sum256(pkg)
	var rel Release
	json.Unmarshal(b, &rel)
	if rel.Build != 10 || rel.Size != int64(len(pkg)) || rel.SHA256 != hex.EncodeToString(sum[:]) || rel.Notes != "first" || rel.Published == 0 {
		t.Fatalf("published %+v", rel)
	}
	if code, _ := s.publish(t, owner, meta, pkg); code != http.StatusConflict {
		t.Fatalf("same build again: %d", code)
	}

	// Any paired device sees it, machines included (their own updates later).
	for _, role := range []pb.DeviceRole{pb.DeviceRole_DEVICE_ROLE_LIMITED, pb.DeviceRole_DEVICE_ROLE_MACHINE} {
		resp, b := s.do(t, "GET", "/v1/app/latest?platform=android", s.tokens[role], nil, nil)
		var got Release
		json.Unmarshal(b, &got)
		if resp.StatusCode != 200 || !reflect.DeepEqual(got, rel) {
			t.Fatalf("latest for %v: %d %+v", role, resp.StatusCode, got)
		}
	}
	if resp, _ := s.do(t, "GET", "/v1/app/latest?platform=ios", owner, nil, nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("ios has no release yet: %d", resp.StatusCode)
	}

	// The package, whole and resumed.
	resp, got := s.do(t, "GET", "/v1/app/android/10/package", limited, nil, nil)
	if resp.StatusCode != 200 || !bytes.Equal(got, pkg) || resp.Header.Get("Content-Type") != "application/vnd.android.package-archive" {
		t.Fatalf("package: %d %d bytes %q", resp.StatusCode, len(got), resp.Header.Get("Content-Type"))
	}
	resp, got = s.do(t, "GET", "/v1/app/android/10/package", limited, nil, http.Header{"Range": {"bytes=30000-"}})
	if resp.StatusCode != http.StatusPartialContent || !bytes.Equal(got, pkg[30000:]) {
		t.Fatalf("resumed package: %d %d bytes", resp.StatusCode, len(got))
	}
	if resp, _ := s.do(t, "GET", "/v1/app/android/10/package", "", nil, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("package without a token: %d", resp.StatusCode)
	}
	for _, path := range []string{"/v1/app/android/9/package", "/v1/app/ios/10/package", "/v1/app/android/x/package", "/v1/app/../10/package"} {
		if resp, _ := s.do(t, "GET", path, owner, nil, nil); resp.StatusCode != http.StatusNotFound {
			t.Fatalf("%s: %d", path, resp.StatusCode)
		}
	}
}

func TestAppReleasesKeepTheLastFew(t *testing.T) {
	s := newAppTestServer(t)
	owner := s.tokens[pb.DeviceRole_DEVICE_ROLE_OWNER]
	for build := 1; build <= 5; build++ {
		meta := map[string]any{"platform": "android", "build": build, "version": "0.1.0"}
		if code, b := s.publish(t, owner, meta, []byte{byte(build)}); code != http.StatusCreated {
			t.Fatalf("publish %d: %d %s", build, code, b)
		}
	}
	files, _ := filepath.Glob(filepath.Join(s.dir, "android", "*"))
	if len(files) != 2*releasesKept {
		t.Fatalf("kept %v", files)
	}
	if _, err := os.Stat(filepath.Join(s.dir, "android", "3.pkg")); err != nil {
		t.Fatal("build 3 should stay")
	}
	if resp, _ := s.do(t, "GET", "/v1/app/android/2/package", owner, nil, nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("build 2 should be gone: %d", resp.StatusCode)
	}
	// A lower build than the latest is refused; so are bad releases.
	for _, meta := range []map[string]any{
		{"platform": "android", "build": 4},
		{"platform": "android", "build": 0},
		{"platform": "windows", "build": 9},
	} {
		if code, _ := s.publish(t, owner, meta, []byte{1}); code != http.StatusConflict && code != http.StatusBadRequest {
			t.Fatalf("publish %v: %d", meta, code)
		}
	}
	if code, _ := s.publish(t, owner, map[string]any{"platform": "android", "build": 9}, nil); code != http.StatusBadRequest {
		t.Fatalf("empty package: %d", code)
	}
}

func TestIOSInstall(t *testing.T) {
	s := newAppTestServer(t)
	owner := s.tokens[pb.DeviceRole_DEVICE_ROLE_OWNER]
	limited := s.tokens[pb.DeviceRole_DEVICE_ROLE_LIMITED]
	pkg := bytes.Repeat([]byte("ipa!"), 1000)
	if code, b := s.publish(t, owner, map[string]any{"platform": "ios", "build": 20, "version": "0.1.0", "commit": "abc"}, pkg); code != http.StatusCreated {
		t.Fatalf("publish: %d %s", code, b)
	}

	if resp, _ := s.do(t, "POST", "/v1/app/ios/20/ticket?bundle_id=com.example.app", "", nil, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("ticket without a token: %d", resp.StatusCode)
	}
	if resp, _ := s.do(t, "POST", "/v1/app/ios/20/ticket", limited, nil, nil); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("ticket without a bundle id: %d", resp.StatusCode)
	}
	if resp, _ := s.do(t, "POST", "/v1/app/ios/21/ticket?bundle_id=com.example.app", limited, nil, nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("ticket for a build that is not there: %d", resp.StatusCode)
	}
	resp, b := s.do(t, "POST", "/v1/app/ios/20/ticket?bundle_id=com.example.app", limited, nil, nil)
	var tk struct {
		Ticket  string `json:"ticket"`
		Expires int64  `json:"expires_at_ms"`
	}
	json.Unmarshal(b, &tk)
	if resp.StatusCode != 200 || len(tk.Ticket) != 32 || tk.Expires != s.clock.now().Add(ticketTTL).UnixMilli() {
		t.Fatalf("ticket: %d %s", resp.StatusCode, b)
	}

	// The system fetches the manifest and the package with the ticket only.
	resp, b = s.do(t, "GET", "/v1/app/ios/20/manifest.plist?t="+tk.Ticket, "", nil, nil)
	m := string(b)
	if resp.StatusCode != 200 || !bytes.Contains(b, []byte("<string>com.example.app</string>")) ||
		!bytes.Contains(b, []byte("/v1/app/ios/20/package?t="+tk.Ticket+"</string>")) || !bytes.Contains(b, []byte("<string>0.1.0</string>")) {
		t.Fatalf("manifest: %d %s", resp.StatusCode, m)
	}
	resp, got := s.do(t, "GET", "/v1/app/ios/20/package?t="+tk.Ticket, "", nil, nil)
	if resp.StatusCode != 200 || !bytes.Equal(got, pkg) {
		t.Fatalf("package with a ticket: %d %d bytes", resp.StatusCode, len(got))
	}
	for _, path := range []string{"/v1/app/ios/20/package?t=wrong", "/v1/app/ios/20/manifest.plist", "/v1/app/android/20/package?t=" + tk.Ticket} {
		if resp, _ := s.do(t, "GET", path, "", nil, nil); resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%s: %d", path, resp.StatusCode)
		}
	}
	s.clock.add(ticketTTL + time.Second)
	if resp, _ := s.do(t, "GET", "/v1/app/ios/20/manifest.plist?t="+tk.Ticket, "", nil, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expired ticket: %d", resp.StatusCode)
	}
}

func TestDaemonBuilds(t *testing.T) {
	s := newAppTestServer(t)
	owner := s.tokens[pb.DeviceRole_DEVICE_ROLE_OWNER]
	machine := s.tokens[pb.DeviceRole_DEVICE_ROLE_MACHINE]
	prog := bytes.Repeat([]byte("MZ"), 5_000)
	linux := []byte("linux bonfire")
	holder := []byte("linux holder")
	sums, sig := disttest.Signed(disttest.Key(t), map[string][]byte{
		"bonfire-windows-amd64.exe": prog, "bonfire-linux-amd64": linux, "holder-linux-amd64": holder, "dist.json": []byte("{}"),
	})
	meta := func(p string, build int64) map[string]any {
		return map[string]any{"platform": p, "build": build, "version": "abc1234", "sums": sums, "sums_sig": sig}
	}
	// Off by default: only firelink release on the hub's machine publishes.
	if code, b := s.publish(t, owner, meta("bonfire-linux-amd64", 140), linux); code != http.StatusForbidden {
		t.Fatalf("published without the switch: %d %s", code, b)
	}
	if code, b := s.publish(t, owner, map[string]any{"platform": "android", "build": 140, "version": "abc1234"}, prog); code != http.StatusCreated {
		t.Fatalf("app releases need no switch: %d %s", code, b)
	}
	s.hub.AllowDaemonUploads(true)
	// A build must come signed, and be the file the signed sums list.
	unsigned := meta("bonfire-linux-amd64", 140)
	delete(unsigned, "sums_sig")
	if code, b := s.publish(t, owner, unsigned, linux); code != http.StatusBadRequest || !strings.Contains(string(b), "not signed") {
		t.Fatalf("unsigned: %d %s", code, b)
	}
	if code, b := s.publish(t, owner, meta("bonfire-linux-amd64", 140), prog); code != http.StatusBadRequest {
		t.Fatalf("another file than the sums list: %d %s", code, b)
	}
	for p, pkg := range map[string][]byte{"bonfire-windows-amd64": prog, "bonfire-linux-amd64": linux, "holder-linux-amd64": holder} {
		if code, b := s.publish(t, owner, meta(p, 140), pkg); code != http.StatusCreated {
			t.Fatalf("publish %s: %d %s", p, code, b)
		}
	}
	// A machine asks for its own platform's build and fetches it; the
	// signed sums come with it.
	resp, b := s.do(t, "GET", "/v1/app/latest?platform=bonfire-windows-amd64", machine, nil, nil)
	var rel Release
	json.Unmarshal(b, &rel)
	if resp.StatusCode != http.StatusOK || rel.Build != 140 || rel.Size != int64(len(prog)) ||
		!bytes.Equal(rel.Sums, sums) || !bytes.Equal(rel.SumsSig, sig) {
		t.Fatalf("latest %d %s", resp.StatusCode, b)
	}
	resp, b = s.do(t, "GET", "/v1/app/bonfire-windows-amd64/140/package", machine, nil, nil)
	if resp.StatusCode != http.StatusOK || !bytes.Equal(b, prog) || !strings.Contains(resp.Header.Get("Content-Disposition"), "bonfire-windows-amd64.exe") {
		t.Fatalf("package %d %v", resp.StatusCode, resp.Header)
	}
	resp, b = s.do(t, "GET", "/v1/app/holder-linux-amd64/140/package", machine, nil, nil)
	if resp.StatusCode != http.StatusOK || !bytes.Equal(b, holder) || !strings.Contains(resp.Header.Get("Content-Disposition"), "holder-linux-amd64") {
		t.Fatalf("holder package %d %v", resp.StatusCode, resp.Header)
	}
	if resp, _ := s.do(t, "GET", "/v1/app/latest?platform=bonfire-darwin-arm64", machine, nil, nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("a platform without builds: %d", resp.StatusCode)
	}
	if code, _ := s.publish(t, machine, meta("bonfire-linux-amd64", 141), linux); code != http.StatusForbidden {
		t.Fatalf("a machine published: %d", code)
	}
	// App releases carry no sums.
	resp, b = s.do(t, "GET", "/v1/app/latest?platform=android", machine, nil, nil)
	if resp.StatusCode != http.StatusOK || bytes.Contains(b, []byte("sums")) {
		t.Fatalf("android latest %d %s", resp.StatusCode, b)
	}
}
