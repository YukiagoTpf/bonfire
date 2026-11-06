package hubupdate

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// fakeRelease serves a release signed with a key of its own.
type fakeRelease struct {
	mu    sync.Mutex
	files map[string][]byte
	pub   ed25519.PublicKey
	key   ed25519.PrivateKey
	srv   *httptest.Server
}

func newFakeRelease(t *testing.T, build int64) *fakeRelease {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeRelease{files: map[string][]byte{}, pub: pub, key: key}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		b, ok := f.files[strings.TrimPrefix(r.URL.Path, "/dl/")]
		f.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(b)
	}))
	t.Cleanup(f.srv.Close)
	f.put(map[string]string{
		"firelink-linux-amd64": "hub amd64",
		"bonfire-darwin-arm64": "mac",
		"firelink.service":     "[Unit]",
		ManifestFile:           fmt.Sprintf(`{"version": "v%d", "build": %d, "commit": "abc1234"}`, build, build),
	})
	return f
}

// put replaces the files, SHA256SUMS and its signature.
func (f *fakeRelease) put(files map[string]string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files = map[string][]byte{}
	var names []string
	for name, body := range files {
		f.files[name] = []byte(body)
		names = append(names, name)
	}
	slices.Sort(names)
	var sums strings.Builder
	for _, name := range names {
		sum := sha256.Sum256([]byte(files[name]))
		fmt.Fprintf(&sums, "%s  %s\n", hex.EncodeToString(sum[:]), name)
	}
	f.files[SumsFile] = []byte(sums.String())
	f.files[SigFile] = ed25519.Sign(f.key, f.files[SumsFile])
}

func (f *fakeRelease) set(name string, body []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if body == nil {
		delete(f.files, name)
	} else {
		f.files[name] = body
	}
}

func (f *fakeRelease) source() *Source {
	return &Source{URL: f.srv.URL + "/dl/", Verify: func(sums, sig []byte) error {
		if !ed25519.Verify(f.pub, sums, sig) {
			return errors.New("bad signature")
		}
		return nil
	}}
}

func TestLatest(t *testing.T) {
	f := newFakeRelease(t, 130)
	rel, err := f.source().Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rel.Build != 130 || rel.Version != "v130" || rel.Commit != "abc1234" || len(rel.Sums) != 4 || len(rel.Sig) != ed25519.SignatureSize {
		t.Fatalf("release %+v", rel)
	}
}

func TestLatestRefuses(t *testing.T) {
	cases := []struct {
		name string
		edit func(f *fakeRelease)
		want string
	}{
		{"not there", func(f *fakeRelease) { f.set(SumsFile, nil) }, "no release there"},
		{"not signed", func(f *fakeRelease) { f.set(SigFile, nil) }, "not signed"},
		{"signed by another key", func(f *fakeRelease) {
			_, other, _ := ed25519.GenerateKey(nil)
			f.set(SigFile, ed25519.Sign(other, f.files[SumsFile]))
		}, "signature does not check out"},
		{"sums changed after signing", func(f *fakeRelease) {
			f.set(SumsFile, append(f.files[SumsFile], "0000000000000000000000000000000000000000000000000000000000000000  evil\n"...))
		}, "signature does not check out"},
		{"dist.json changed", func(f *fakeRelease) {
			f.set(ManifestFile, []byte(`{"version": "v999", "build": 999}`))
		}, "dist.json does not match"},
		{"no dist.json listed", func(f *fakeRelease) { f.put(map[string]string{"firelink-linux-amd64": "hub"}) }, "does not list dist.json"},
		{"no build", func(f *fakeRelease) {
			f.put(map[string]string{ManifestFile: `{"version": "v1"}`})
		}, "no version or build"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeRelease(t, 130)
			c.edit(f)
			_, err := f.source().Latest(context.Background())
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want %q", err, c.want)
			}
		})
	}
	// The keys built in did not sign the test's release.
	f := newFakeRelease(t, 130)
	if _, err := (&Source{URL: f.srv.URL + "/dl"}).Latest(context.Background()); err == nil || !strings.Contains(err.Error(), "signature does not check out") {
		t.Fatalf("built-in keys: %v", err)
	}
	f.set(SumsFile, nil)
	if _, err := f.source().Latest(context.Background()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
}

func TestFetchAll(t *testing.T) {
	f := newFakeRelease(t, 130)
	src := f.source()
	rel, err := src.Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := src.FetchAll(context.Background(), rel, dir); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"firelink-linux-amd64", "bonfire-darwin-arm64", "firelink.service", ManifestFile, SumsFile, SigFile} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if string(b) != string(f.files[name]) {
			t.Fatalf("%s: %q", name, b)
		}
		if st, _ := os.Stat(filepath.Join(dir, name)); st.Mode().Perm() != 0o644 {
			t.Fatalf("%s mode %v", name, st.Mode())
		}
	}

	// A file swapped after the release was signed.
	f.set("bonfire-darwin-arm64", []byte("tampered"))
	err = src.FetchAll(context.Background(), rel, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "bonfire-darwin-arm64 does not match SHA256SUMS") {
		t.Fatalf("tampered: %v", err)
	}
	if err := src.Fetch(context.Background(), rel, "other", filepath.Join(t.TempDir(), "other")); err == nil {
		t.Fatal("a file the release does not list came down")
	}
}

func TestNewSource(t *testing.T) {
	s, err := NewSource("")
	if err != nil || s.URL != DefaultURL {
		t.Fatalf("default: %v %v", s, err)
	}
	if s, err := NewSource("https://downloads.example.com/bonfire/"); err != nil || s.URL != "https://downloads.example.com/bonfire" {
		t.Fatalf("own: %v %v", s, err)
	}
	for _, bad := range []string{"downloads.example.com", "ftp://downloads.example.com", "https://"} {
		if _, err := NewSource(bad); err == nil {
			t.Fatalf("%q passed", bad)
		}
	}
}
