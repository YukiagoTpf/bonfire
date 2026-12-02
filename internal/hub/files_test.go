package hub

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func idOf(data []byte) string {
	sum := sha256.Sum256(data)
	return BlobID(sum[:])
}

func TestBlobs(t *testing.T) {
	dir := t.TempDir()
	c := &clock{t: time.UnixMilli(1_800_000_000_000)}
	b, err := OpenBlobs(dir, 10)
	if err != nil {
		t.Fatal(err)
	}
	b.now = c.now
	put := func(data, want string, limit int64) (*BlobMeta, error) {
		return b.Put("f.txt", "text/plain", strings.NewReader(data), limit, want)
	}
	m, err := put("hello", "", 100)
	if err != nil || m.ID != idOf([]byte("hello")) || m.Size != 5 {
		t.Fatalf("put: %v %v", m, err)
	}
	if again, err := put("hello", "", 100); err != nil || again.ID != m.ID || b.total != 5 {
		t.Fatalf("the same content is kept once: %v %v total %d", again, err, b.total)
	}
	if _, err := put("other", idOf([]byte("else")), 100); !errors.Is(err, ErrBlobMismatch) {
		t.Fatalf("mismatch: %v", err)
	}
	if _, err := put("toolong", "", 3); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("limit: %v", err)
	}
	c.add(time.Minute)
	if _, err := put("abcdef", "", 100); err != nil {
		t.Fatal(err)
	}
	if b.Has(m.ID) {
		t.Fatal("the least recently used file must make room")
	}
	if _, err := put("01234567890", "", 100); !errors.Is(err, ErrBlobsFull) {
		t.Fatalf("larger than the room: %v", err)
	}

	reopened, err := OpenBlobs(dir, 10)
	if err != nil || !reopened.Has(idOf([]byte("abcdef"))) || reopened.total != 6 {
		t.Fatalf("reopen: %v total %d", err, reopened.total)
	}
	c.add(8 * 24 * time.Hour)
	b.Sweep()
	if b.Has(idOf([]byte("abcdef"))) {
		t.Fatal("files unused for a week go")
	}
}

func TestUploadAndFetch(t *testing.T) {
	th := newTestHub(t)
	blobs, err := OpenBlobs(t.TempDir(), DefaultBlobsMax)
	if err != nil {
		t.Fatal(err)
	}
	th.SetBlobs(blobs)
	d := th.connect(t)
	d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_IDLE}))
	key := th.skey("claude:a")
	waitFor(t, "session", func() bool { return th.fleet.session(key) != nil })
	srv := httptest.NewServer(th.Handler())
	t.Cleanup(srv.Close)
	s := &appTestServer{url: srv.URL, tokens: map[pb.DeviceRole]string{}}
	for _, role := range []pb.DeviceRole{pb.DeviceRole_DEVICE_ROLE_OWNER, pb.DeviceRole_DEVICE_ROLE_LIMITED, pb.DeviceRole_DEVICE_ROLE_MACHINE} {
		code, _ := th.store.CreatePairCode(role, role.String(), time.Minute)
		_, token, err := th.store.RedeemPairCode(code, "test")
		if err != nil {
			t.Fatal(err)
		}
		s.tokens[role] = token
	}
	owner := s.tokens[pb.DeviceRole_DEVICE_ROLE_OWNER]

	photo := bytes.Repeat([]byte("0123456789"), 250_000) // 2.5 MB: three parts
	upload := func(token, session string, body []byte) (*http.Response, []byte) {
		q := url.Values{"session": {session}, "name": {"my photo.png"}}
		return s.do(t, "POST", "/v1/uploads?"+q.Encode(), token, bytes.NewReader(body), http.Header{"Content-Type": {"image/png"}})
	}
	if resp, _ := upload(s.tokens[pb.DeviceRole_DEVICE_ROLE_MACHINE], key, photo); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a machine uploads: %d", resp.StatusCode)
	}
	if resp, _ := upload(owner, th.skey("claude:nope"), photo); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown session: %d", resp.StatusCode)
	}
	resp, body := upload(owner, key, photo)
	var got struct {
		BlobID string `json:"blob_id"`
		Name   string `json:"name"`
		Size   int64  `json:"size"`
	}
	if resp.StatusCode != http.StatusCreated || json.Unmarshal(body, &got) != nil || got.BlobID != idOf(photo) || got.Name != "my_photo.png" {
		t.Fatalf("upload: %d %s", resp.StatusCode, body)
	}
	d.mu.Lock()
	onMachine := d.put[got.BlobID+"/my_photo.png"]
	d.mu.Unlock()
	if !bytes.Equal(onMachine, photo) {
		t.Fatalf("the machine got %d bytes, want %d", len(onMachine), len(photo))
	}

	// For the first message of a session not started yet: by environment.
	note := []byte("first message")
	byEnv := func(token, env string) *http.Response {
		q := url.Values{"env": {env}, "name": {"notes.txt"}}
		resp, _ := s.do(t, "POST", "/v1/uploads?"+q.Encode(), token, bytes.NewReader(note), http.Header{"Content-Type": {"text/plain"}})
		return resp
	}
	if resp := byEnv(s.tokens[pb.DeviceRole_DEVICE_ROLE_LIMITED], th.dev.ID+"/native"); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a device that may not start sessions: %d", resp.StatusCode)
	}
	if resp := byEnv(owner, th.dev.ID+"/wsl:Nope"); resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("an environment not there: %d", resp.StatusCode)
	}
	if resp := byEnv(owner, th.dev.ID); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("no environment named: %d", resp.StatusCode)
	}
	d.send(t, &pb.Envelope{Body: &pb.Envelope_EnvUpdate{EnvUpdate: &pb.EnvUpdate{Env: &pb.EnvInfo{
		EnvId: "native", Status: pb.EnvStatus_ENV_STATUS_HOST_STARTING,
	}}}})
	waitFor(t, "herdr starting", func() bool {
		th.mu.Lock()
		defer th.mu.Unlock()
		return th.envs[th.dev.ID+"/native"].GetStatus() == pb.EnvStatus_ENV_STATUS_HOST_STARTING
	})
	if resp := byEnv(owner, th.dev.ID+"/native"); resp.StatusCode != http.StatusCreated {
		t.Fatalf("upload by environment while herdr starts: %d", resp.StatusCode)
	}
	d.mu.Lock()
	onMachine, sid := d.put[idOf(note)+"/notes.txt"], d.putFor[idOf(note)]
	d.mu.Unlock()
	if !bytes.Equal(onMachine, note) || sid != "" {
		t.Fatalf("the machine got %q for session %q", onMachine, sid)
	}

	resp, body = s.do(t, "GET", "/v1/blobs/"+got.BlobID, owner, nil, http.Header{"Range": {"bytes=0-9"}})
	if resp.StatusCode != http.StatusPartialContent || string(body) != "0123456789" || resp.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("range: %d %q %v", resp.StatusCode, body, resp.Header)
	}

	// A file only the machine has comes up the first time someone asks.
	shot := bytes.Repeat([]byte("x"), 1_500_000)
	d.mu.Lock()
	d.kept[idOf(shot)] = shot
	d.mu.Unlock()
	path := "/v1/blobs/" + idOf(shot) + "?session=" + url.QueryEscape(key)
	if resp, _ := s.do(t, "GET", "/v1/blobs/"+idOf(shot), owner, nil, nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("without the session the hub cannot know where it is: %d", resp.StatusCode)
	}
	for i := 0; i < 2; i++ {
		resp, body = s.do(t, "GET", path, owner, nil, nil)
		if resp.StatusCode != http.StatusOK || !bytes.Equal(body, shot) {
			t.Fatalf("fetch %d: %d, %d bytes", i, resp.StatusCode, len(body))
		}
	}
	d.mu.Lock()
	reads := d.reads
	d.mu.Unlock()
	if reads != 2 {
		t.Fatalf("read %d parts from the machine, want 2 (once)", reads)
	}
	missing := "/v1/blobs/" + idOf([]byte("gone")) + "?session=" + url.QueryEscape(key)
	if resp, _ := s.do(t, "GET", missing, owner, nil, nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("a file the machine does not have: %d", resp.StatusCode)
	}
	d.disconnect()
	if resp, _ := s.do(t, "GET", missing, owner, nil, nil); resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("machine offline: %d", resp.StatusCode)
	}
}
