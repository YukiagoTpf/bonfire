package daemon

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/dist"
	"github.com/YukiagoTpf/bonfire/internal/dist/disttest"
)

// fakeReleases is a hub with one build per platform, signed together.
type fakeReleases struct {
	builds  map[string][]byte // platform → program
	build   int64
	damaged bool
	key     ed25519.PrivateKey
	// sign changes what the hub says about the signature.
	sign     func(sums, sig []byte) ([]byte, []byte)
	requests atomic.Int32
	// noHolders makes it a hub from before holder distribution, which
	// answers 400 for a holder platform.
	noHolders bool
	// packageStatus, per platform, is what downloading its package answers
	// instead of the package; damagedPlatform garbles that platform's only.
	packageStatus   map[string]int
	damagedPlatform map[string]bool

	mu        sync.Mutex
	downloads map[string]int // platform → package downloads
}

func (f *fakeReleases) downloaded(platform string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.downloads[platform]
}

func (f *fakeReleases) sums() (sums, sig []byte) {
	files := map[string][]byte{"dist.json": []byte("{}")}
	for p, b := range f.builds {
		files[dist.PlatformFile(p)] = b
	}
	sums, sig = disttest.Signed(f.key, files)
	if f.sign != nil {
		return f.sign(sums, sig)
	}
	return sums, sig
}

func (f *fakeReleases) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.requests.Add(1)
	if r.Header.Get("Authorization") != "Bonfire tok" {
		http.Error(w, "no", http.StatusUnauthorized)
		return
	}
	if r.URL.Path == "/v1/app/latest" {
		if f.noHolders && strings.HasPrefix(r.URL.Query().Get("platform"), "holder-") {
			// As internal/hub's appLatest answers for a platform it does not know.
			http.Error(w, `{"error":"unknown platform"}`, http.StatusBadRequest)
			return
		}
		b, ok := f.builds[r.URL.Query().Get("platform")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		sum := sha256.Sum256(b)
		sums, sig := f.sums()
		json.NewEncoder(w).Encode(map[string]any{"build": f.build, "version": "v" + fmt.Sprint(f.build), "size": len(b), "sha256": hex.EncodeToString(sum[:]),
			"sums": sums, "sums_sig": sig})
		return
	}
	for p, b := range f.builds {
		if r.URL.Path == fmt.Sprintf("/v1/app/%s/%d/package", p, f.build) {
			f.mu.Lock()
			if f.downloads == nil {
				f.downloads = make(map[string]int)
			}
			f.downloads[p]++
			f.mu.Unlock()
			if status := f.packageStatus[p]; status != 0 {
				http.Error(w, "no", status)
				return
			}
			if f.damaged || f.damagedPlatform[p] {
				b = append([]byte("x"), b[1:]...)
			}
			w.Write(b)
			return
		}
	}
	http.NotFound(w, r)
}

type updateRig struct {
	u       *Updater
	hub     *fakeReleases
	exe     string
	stopped chan struct{}
}

func newUpdateRig(t *testing.T, goos string) *updateRig {
	t.Helper()
	t.Cleanup(func() { updated.Store(false) })
	f := &fakeReleases{build: 11, builds: map[string][]byte{
		dist.Platform(goos, "amd64"):       []byte("new bonfire"),
		dist.HolderPlatform(goos, "amd64"): []byte("new holder"),
	}, key: disttest.Key(t)}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	home := t.TempDir()
	dir := filepath.Join(home, "bin")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "bonfire")
	os.WriteFile(exe, []byte("old bonfire"), 0o755)
	r := &updateRig{hub: f, exe: exe, stopped: make(chan struct{})}
	r.u = &Updater{
		creds: &Credentials{HubURL: srv.URL, Token: "tok"}, log: slog.New(slog.DiscardHandler), http: srv.Client(),
		goos: goos, goarch: "amd64", build: 10, exe: exe,
		tryRun:    func(context.Context, string) error { return nil },
		tryHolder: func(context.Context, string) error { return nil },
		stop:      func() { close(r.stopped) },
	}
	return r
}

func (r *updateRig) program(t *testing.T) string {
	t.Helper()
	b, _ := os.ReadFile(r.exe)
	return string(b)
}

func TestUpdateReplacesTheProgram(t *testing.T) {
	r := newUpdateRig(t, "linux")
	msg, err := r.u.Check(context.Background())
	if err != nil || !strings.Contains(msg, "build 11") {
		t.Fatalf("%q %v", msg, err)
	}
	if r.program(t) != "new bonfire" {
		t.Fatalf("program is %q", r.program(t))
	}
	holderName := "bonfire-holder-1"
	if r.u.goos == "windows" {
		holderName += ".exe"
	}
	if data, err := os.ReadFile(filepath.Join(filepath.Dir(r.exe), holderName)); err != nil || string(data) != "new holder" {
		t.Fatalf("installed holder %q: %v", data, err)
	}
	if b, _ := os.ReadFile(r.exe + ".old"); string(b) != "old bonfire" {
		t.Fatalf("old program kept as %q", b)
	}
	<-r.stopped
	if !Updated() {
		t.Fatal("the daemon must end for the new build")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(r.exe), "bonfire.new")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the download was left behind")
	}
}

func TestUpdateRefusesADamagedBuild(t *testing.T) {
	r := newUpdateRig(t, "linux")
	r.hub.damaged = true
	if _, err := r.u.Check(context.Background()); err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Fatalf("damaged: %v", err)
	}
	if r.program(t) != "old bonfire" || Updated() {
		t.Fatal("a damaged build replaced the program")
	}
	// One that does not run is refused too.
	r.hub.damaged = false
	r.u.tryRun = func(context.Context, string) error { return errors.New("exec format error") }
	if _, err := r.u.Check(context.Background()); err == nil || r.program(t) != "old bonfire" {
		t.Fatalf("a build that does not run: %v", err)
	}
}

func TestUpdateTakesSignedBuildsOnly(t *testing.T) {
	_, other, _ := dist.GenerateKey()
	for name, sign := range map[string]func(sums, sig []byte) ([]byte, []byte){
		// A hub from before signed releases.
		"no signature": func(sums, sig []byte) ([]byte, []byte) { return nil, nil },
		"no sums":      func(sums, sig []byte) ([]byte, []byte) { return nil, sig },
		"another key": func(sums, sig []byte) ([]byte, []byte) {
			return sums, ed25519.Sign(other, sums)
		},
		"changed sums": func(sums, sig []byte) ([]byte, []byte) {
			return append(sums, []byte(strings.Repeat("0", 64)+"  extra\n")...), sig
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newUpdateRig(t, "linux")
			r.hub.sign = sign
			_, err := r.u.Check(context.Background())
			if err == nil || !strings.Contains(err.Error(), "not updating to build 11") {
				t.Fatalf("check: %v", err)
			}
			if r.program(t) != "old bonfire" || Updated() {
				t.Fatal("an unsigned build replaced the program")
			}
			// Asked by the hub, it says why at once.
			if _, err := r.u.Start(context.Background()); err == nil || !strings.Contains(err.Error(), "not updating") {
				t.Fatalf("start: %v", err)
			}
		})
	}

	// Signed sums that list another program than the one the hub gives.
	r := newUpdateRig(t, "linux")
	r.hub.sign = func(sums, sig []byte) ([]byte, []byte) {
		return disttest.Signed(r.hub.key, map[string][]byte{
			"bonfire-linux-amd64": []byte("the signed one"),
			"holder-linux-amd64":  r.hub.builds[dist.HolderPlatform("linux", "amd64")],
		})
	}
	if _, err := r.u.Check(context.Background()); err == nil || !strings.Contains(err.Error(), "not the file the signed SHA256SUMS lists") {
		t.Fatalf("another program: %v", err)
	}
	if r.program(t) != "old bonfire" {
		t.Fatal("replaced")
	}
}

func TestUpdateLeavesAloneWhenItShould(t *testing.T) {
	r := newUpdateRig(t, "linux")
	r.u.build = 11
	if msg, err := r.u.Check(context.Background()); err != nil || !strings.Contains(msg, "up to date") {
		t.Fatalf("same build: %q %v", msg, err)
	}
	r.hub.requests.Store(0)
	r.u.build = 0
	if msg, _ := r.u.Check(context.Background()); !strings.Contains(msg, "local build") || r.hub.requests.Load() != 0 {
		t.Fatalf("a local build asked the hub: %q", msg)
	}
	r.u.build, r.u.exe = 10, ""
	if msg, _ := r.u.Check(context.Background()); !strings.Contains(msg, "not running the installed program") || r.hub.requests.Load() != 0 {
		t.Fatalf("not the installed program: %q", msg)
	}
	r.u.exe = r.exe
	delete(r.hub.builds, dist.Platform("linux", "amd64"))
	if msg, err := r.u.Check(context.Background()); err != nil || !strings.Contains(msg, "up to date") {
		t.Fatalf("no build for this platform: %q %v", msg, err)
	}
	if r.program(t) != "old bonfire" || Updated() {
		t.Fatal("updated anyway")
	}
}

func TestUpdateOnWindowsBringsTheLinuxBuild(t *testing.T) {
	r := newUpdateRig(t, "windows")
	r.hub.builds[dist.Platform("linux", "amd64")] = []byte("new linux bonfire")
	r.hub.builds[dist.HolderPlatform("linux", "amd64")] = []byte("new linux holder")
	r.u.tryHolder = func(_ context.Context, path string) error {
		if strings.Contains(path, "holder-linux") {
			return errors.New("a Windows daemon cannot execute a Linux holder")
		}
		return nil
	}
	if _, err := r.u.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	linux := filepath.Join(filepath.Dir(r.exe), "bonfire-linux")
	if b, _ := os.ReadFile(linux); string(b) != "new linux bonfire" {
		t.Fatalf("Linux build %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(filepath.Dir(r.exe), "holder-linux")); string(b) != "new linux holder" {
		t.Fatalf("Linux holder %q", b)
	}
	if r.program(t) != "new bonfire" {
		t.Fatalf("program is %q", r.program(t))
	}

	// The Linux build is checked the same way.
	os.WriteFile(linux, []byte("old linux bonfire"), 0o755)
	r.hub.sign = func(sums, sig []byte) ([]byte, []byte) {
		return disttest.Signed(r.hub.key, map[string][]byte{"bonfire-linux-amd64": []byte("another linux bonfire")})
	}
	if err := r.u.fetchLinux(context.Background(), filepath.Dir(r.exe)); err == nil {
		t.Fatal("an unsigned Linux build passed")
	}
	if b, _ := os.ReadFile(linux); string(b) != "old linux bonfire" {
		t.Fatalf("Linux build replaced with %q", b)
	}
}

func TestUpdateContinuesWhenHubHasNoHolder(t *testing.T) {
	r := newUpdateRig(t, "linux")
	delete(r.hub.builds, dist.HolderPlatform("linux", "amd64"))
	var logs bytes.Buffer
	r.u.log = slog.New(slog.NewTextHandler(&logs, nil))
	r.u.build = 11
	for range 2 {
		if _, err := r.u.Check(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	r.u.build = 10
	if _, err := r.u.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if r.program(t) != "new bonfire" || strings.Count(logs.String(), "hub has no holder build") != 1 {
		t.Fatalf("program=%q logs=%q", r.program(t), logs.String())
	}
}

func TestUpdateInstallsHolderWhenBonfireIsCurrent(t *testing.T) {
	r := newUpdateRig(t, "linux")
	r.u.build = r.hub.build
	msg, err := r.u.Check(context.Background())
	if err != nil || !strings.Contains(msg, "up to date") {
		t.Fatalf("check = %q, %v", msg, err)
	}
	path := filepath.Join(filepath.Dir(r.exe), "bonfire-holder-1")
	if data, err := os.ReadFile(path); err != nil || string(data) != "new holder" {
		t.Fatalf("installed holder %q: %v", data, err)
	}
	if r.program(t) != "old bonfire" || Updated() {
		t.Fatal("the current bonfire was replaced")
	}
}

// holderPath is the installed holder for this daemon's protocol in a rig.
func (r *updateRig) holderPath() string {
	name := "bonfire-holder-1"
	if r.u.goos == "windows" {
		name += ".exe"
	}
	return filepath.Join(filepath.Dir(r.exe), name)
}

// checkUpdatesBonfire runs a check for build 11 over build 10 and requires
// bonfire to be replaced whatever happened to the holder.
func (r *updateRig) checkUpdatesBonfire(t *testing.T) {
	t.Helper()
	r.u.build = 10
	msg, err := r.u.Check(context.Background())
	if err != nil || !strings.Contains(msg, "updated to build 11") {
		t.Fatalf("check = %q, %v", msg, err)
	}
	select {
	case <-r.stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("did not restart")
	}
	if r.program(t) != "new bonfire" || !Updated() {
		t.Fatalf("program is %q", r.program(t))
	}
}

// A hub on a firelink from before holder distribution answers 400 (unknown
// platform) for holder-*; bonfire updates from it as before.
func TestUpdateCarriesOnWhenAnOldHubDoesNotKnowHolders(t *testing.T) {
	r := newUpdateRig(t, "linux")
	r.hub.noHolders = true
	var logs bytes.Buffer
	r.u.log = slog.New(slog.NewTextHandler(&logs, nil))
	r.u.build = 11
	if msg, err := r.u.Check(context.Background()); err != nil || !strings.Contains(msg, "up to date") {
		t.Fatalf("up to date: %q, %v", msg, err)
	}
	r.checkUpdatesBonfire(t)
	if _, err := os.Stat(r.holderPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("holder from a hub without holders: %v", err)
	}
	if strings.Count(logs.String(), "hub has no holder build") != 1 || strings.Contains(logs.String(), "level=WARN") {
		t.Fatalf("logs %q", logs.String())
	}
}

func TestUpdateOnWindowsCarriesOnWhenAnOldHubDoesNotKnowHolders(t *testing.T) {
	r := newUpdateRig(t, "windows")
	r.hub.noHolders = true
	r.hub.builds[dist.Platform("linux", "amd64")] = []byte("new linux bonfire")
	var logs bytes.Buffer
	r.u.log = slog.New(slog.NewTextHandler(&logs, nil))
	r.checkUpdatesBonfire(t)
	if b, _ := os.ReadFile(filepath.Join(filepath.Dir(r.exe), "bonfire-linux")); string(b) != "new linux bonfire" {
		t.Fatalf("Linux build %q", b)
	}
	if strings.Contains(logs.String(), "level=WARN") {
		t.Fatalf("a hub without holders is not a failure: %q", logs.String())
	}
}

// A holder for another protocol major is downloaded once, not installed,
// and does not hold bonfire back: the bonfire build that speaks its
// protocol installs it.
func TestUpdateSkipsAHolderForAnotherProtocol(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake holder is a shell script")
	}
	// 2 is the next major; 10 also contains "protocol 1", so the match
	// must be exact.
	for _, major := range []int{2, 10} {
		t.Run(fmt.Sprint(major), func(t *testing.T) {
			r := newUpdateRig(t, "linux")
			holder := dist.HolderPlatform("linux", "amd64")
			r.hub.builds[holder] = []byte(fmt.Sprintf("#!/bin/sh\necho 'bonfire-holder dist-next (holder %d.0.0, protocol %d)'\n", major, major))
			r.u.tryHolder = tryRunHolder
			var logs bytes.Buffer
			r.u.log = slog.New(slog.NewTextHandler(&logs, nil))
			r.u.build = 11
			for range 2 {
				if msg, err := r.u.Check(context.Background()); err != nil || !strings.Contains(msg, "up to date") {
					t.Fatalf("up to date: %q, %v", msg, err)
				}
			}
			if n := r.hub.downloaded(holder); n != 1 {
				t.Fatalf("the skipped holder was downloaded %d times", n)
			}
			r.checkUpdatesBonfire(t)
			if _, err := os.Stat(r.holderPath()); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("a holder for protocol %d was installed as protocol 1: %v", major, err)
			}
			if !strings.Contains(logs.String(), "not installing holder build for another protocol") || !strings.Contains(logs.String(), fmt.Sprintf("protocol=%d", major)) {
				t.Fatalf("logs %q", logs.String())
			}

			// The hub's next holder build is looked at again.
			r.hub.builds[holder] = []byte("#!/bin/sh\necho 'bonfire-holder dist-next (holder 1.0.1, protocol 1)'\n")
			updated.Store(false)
			r.u.build = 11
			if _, err := r.u.Check(context.Background()); err != nil {
				t.Fatal(err)
			}
			if b, err := os.ReadFile(r.holderPath()); err != nil || !bytes.Equal(b, r.hub.builds[holder]) {
				t.Fatalf("holder for this protocol %q: %v", b, err)
			}
		})
	}
}

// A holder download that fails or comes down damaged is logged; bonfire
// updates all the same.
func TestUpdateCarriesOnWhenTheHolderDownloadFails(t *testing.T) {
	holder := dist.HolderPlatform("linux", "amd64")
	for name, breakIt := range map[string]func(*fakeReleases){
		"5xx":          func(f *fakeReleases) { f.packageStatus = map[string]int{holder: http.StatusServiceUnavailable} },
		"damaged":      func(f *fakeReleases) { f.damagedPlatform = map[string]bool{holder: true} },
		"does not run": func(f *fakeReleases) {},
	} {
		t.Run(name, func(t *testing.T) {
			r := newUpdateRig(t, "linux")
			breakIt(r.hub)
			if name == "does not run" {
				r.u.tryHolder = func(context.Context, string) error { return errors.New("exec format error") }
			}
			var logs bytes.Buffer
			r.u.log = slog.New(slog.NewTextHandler(&logs, nil))
			r.u.build = 11
			if msg, err := r.u.Check(context.Background()); err != nil || !strings.Contains(msg, "up to date") {
				t.Fatalf("up to date: %q, %v", msg, err)
			}
			r.checkUpdatesBonfire(t)
			if _, err := os.Stat(r.holderPath()); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("a broken holder was installed: %v", err)
			}
			if !strings.Contains(logs.String(), "holder update failed") {
				t.Fatalf("logs %q", logs.String())
			}
		})
	}
}

// A machine that installed a newer dist by hand (bonfire build 12, its
// holder with it) does not go back to the hub's older holder (build 11),
// which only differs by hash. With no holder there, the hub's still comes.
func TestUpdateDoesNotDowngradeTheHolder(t *testing.T) {
	for _, goos := range []string{"linux", "windows"} {
		t.Run(goos, func(t *testing.T) {
			r := newUpdateRig(t, goos)
			r.u.build = 12
			linuxHolder := filepath.Join(filepath.Dir(r.exe), "holder-linux")
			if goos == "windows" {
				r.hub.builds[dist.HolderPlatform("linux", "amd64")] = []byte("older linux holder")
				if err := os.WriteFile(linuxHolder, []byte("newer linux holder"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(r.holderPath(), []byte("newer holder"), 0o755); err != nil {
				t.Fatal(err)
			}
			if msg, err := r.u.Check(context.Background()); err != nil || !strings.Contains(msg, "up to date") {
				t.Fatalf("check: %q %v", msg, err)
			}
			if b, _ := os.ReadFile(r.holderPath()); string(b) != "newer holder" {
				t.Fatalf("holder went back to %q", b)
			}
			if n := r.hub.downloaded(dist.HolderPlatform(goos, "amd64")); n != 0 {
				t.Fatalf("the older holder was downloaded %d times", n)
			}
			if goos == "windows" {
				if b, _ := os.ReadFile(linuxHolder); string(b) != "newer linux holder" {
					t.Fatalf("Linux holder went back to %q", b)
				}
			}

			if err := os.Remove(r.holderPath()); err != nil {
				t.Fatal(err)
			}
			if _, err := r.u.Check(context.Background()); err != nil {
				t.Fatal(err)
			}
			if b, _ := os.ReadFile(r.holderPath()); string(b) != "new holder" {
				t.Fatalf("no holder, and the hub's was not installed: %q", b)
			}
		})
	}
}

// More ways the hub's holder can fail: bonfire updates in each, and its
// package is fetched once.
func TestUpdateCarriesOnWhenTheHubsHolderAnswerFails(t *testing.T) {
	for _, goos := range []string{"linux", "windows"} {
		for name, holderLatest := range map[string]http.HandlerFunc{
			"latest 500": func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "boom", http.StatusInternalServerError)
			},
			"latest garbage": func(w http.ResponseWriter, r *http.Request) {
				w.Write([]byte("{not json"))
			},
			"unsigned": func(w http.ResponseWriter, r *http.Request) {
				json.NewEncoder(w).Encode(map[string]any{"build": 11, "version": "v11", "size": 3, "sha256": strings.Repeat("a", 64)})
			},
			"401": func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "no", http.StatusUnauthorized)
			},
		} {
			t.Run(goos+"/"+name, func(t *testing.T) {
				r := newUpdateRig(t, goos)
				if goos == "windows" {
					r.hub.builds[dist.Platform("linux", "amd64")] = []byte("new linux bonfire")
					r.hub.builds[dist.HolderPlatform("linux", "amd64")] = []byte("new linux holder")
				}
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
					if req.URL.Path == "/v1/app/latest" && strings.HasPrefix(req.URL.Query().Get("platform"), "holder-") {
						holderLatest(w, req)
						return
					}
					r.hub.ServeHTTP(w, req)
				}))
				defer srv.Close()
				r.u.creds.HubURL = srv.URL
				r.u.http = srv.Client()
				r.checkUpdatesBonfire(t)
				if n := r.hub.downloaded(dist.Platform(goos, "amd64")); n != 1 {
					t.Fatalf("bonfire downloaded %d times", n)
				}
				if msg, err := r.u.Check(context.Background()); err != nil || !strings.Contains(msg, "restarting") {
					t.Fatalf("second check: %q %v", msg, err)
				}
				if n := r.hub.downloaded(dist.Platform(goos, "amd64")); n != 1 {
					t.Fatalf("bonfire downloaded %d times", n)
				}
				if goos == "windows" {
					if b, _ := os.ReadFile(filepath.Join(filepath.Dir(r.exe), "bonfire-linux")); string(b) != "new linux bonfire" {
						t.Fatalf("linux bonfire %q", b)
					}
				}
			})
		}
	}
}

// After an update to a build with a new holder protocol major there is no
// holder for it: Run fetches one at once, not at the first check two
// minutes on, and leaves bonfire's own update to that check.
func TestRunFetchesAMissingHolderAtOnce(t *testing.T) {
	r := newUpdateRig(t, "linux")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.u.Run(ctx); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if b, _ := os.ReadFile(r.holderPath()); string(b) == "new holder" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the missing holder was not fetched at start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	if n := r.hub.downloaded(dist.Platform("linux", "amd64")); n != 0 || r.program(t) != "old bonfire" || Updated() {
		t.Fatalf("bonfire updated at start (%d downloads)", n)
	}

	// With the holder there, starting asks the hub nothing.
	r.hub.requests.Store(0)
	r.u.ensureHolder(context.Background())
	if n := r.hub.requests.Load(); n != 0 {
		t.Fatalf("%d requests with the holder installed", n)
	}
}

func TestCheckHolderVersion(t *testing.T) {
	for out, want := range map[string]string{
		"bonfire-holder dist-abc (holder 1.0.0, protocol 1)\n": "",
		"bonfire-holder dev (holder 1.0.0, protocol 1)":        "",
		"bonfire-holder dev (holder 1.0.0, protocol 10)\n":     "protocol 10",
		"bonfire-holder dev (holder 2.0.0, protocol 2)":        "protocol 2",
		"bonfire-holder dev (holder 1.0.0, protocol 1":         "it says",
		"bonfire-holder dev (holder 1.0.0, protocol 1) extra":  "it says",
		"bonfire dev": "it says",
		"":            "it says",
	} {
		err := checkHolderVersion(out)
		var other *holderProtocolError
		switch {
		case want == "" && err != nil:
			t.Errorf("%q: %v", out, err)
		case want == "":
		case strings.HasPrefix(want, "protocol") && (!errors.As(err, &other) || fmt.Sprintf("protocol %d", other.got) != want):
			t.Errorf("%q: %v, want another protocol (%s)", out, err, want)
		case want == "it says" && (err == nil || errors.As(err, &other)):
			t.Errorf("%q: %v, want it refused", out, err)
		}
	}
}

// minimalPE is just enough of a console program for the subsystem patch.
func minimalPE(tag string) []byte {
	b := make([]byte, 0x40+4+20+96)
	copy(b, "MZ")
	binary.LittleEndian.PutUint32(b[0x3c:], 0x40)
	copy(b[0x40:], "PE\x00\x00")
	binary.LittleEndian.PutUint16(b[0x40+4+20+68:], 3) // console
	return append(b, tag...)
}

func TestUpdateOnWindowsRefreshesTheWindowlessCopy(t *testing.T) {
	r := newUpdateRig(t, "windows")
	prog := minimalPE("new")
	r.hub.builds[dist.Platform("windows", "amd64")] = prog
	gui := filepath.Join(filepath.Dir(r.exe), "bonfirew.exe")
	os.WriteFile(gui, minimalPE("old"), 0o755)
	if _, err := r.u.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(gui)
	if !strings.HasSuffix(string(b), "new") || binary.LittleEndian.Uint16(b[0x40+4+20+68:]) != 2 {
		t.Fatalf("the windowless copy is not the new build: %q", b[len(b)-3:])
	}
	if p, _ := os.ReadFile(r.exe); !bytes.Equal(p, prog) {
		t.Fatal("bonfire.exe is not the new build")
	}
}

func TestUpdateAskedByTheHub(t *testing.T) {
	r := newUpdateRig(t, "linux")
	r.u.build = 11
	got, err := r.u.Start(context.Background())
	if err != nil || got.Build != 0 || got.Message != "up to date (build 11)" {
		t.Fatalf("up to date: %v %v", got, err)
	}

	// A newer build: the answer comes first, the update after it.
	r.u.build = 10
	got, err = r.u.Start(context.Background())
	if err != nil || got.Build != 11 {
		t.Fatalf("start %v %v", got, err)
	}
	select {
	case <-r.stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("did not restart")
	}
	if r.program(t) != "new bonfire" {
		t.Fatalf("program %q", r.program(t))
	}

	r.u.exe = ""
	if _, err := r.u.Start(context.Background()); err == nil {
		t.Fatal("a daemon that does not update itself started an update")
	}
}

// The periodic check and the hub's UpdateDaemon restart only once the
// restart gate (the runtime's idle sessions) lets them; the hub's answer
// does not wait for it. `bonfire update` on the machine does not wait.
func TestUpdateRestartWaitsForTheGate(t *testing.T) {
	r := newUpdateRig(t, "linux")
	release := make(chan struct{})
	var gated atomic.Int32
	r.u.SetRestartGate(func(context.Context) {
		gated.Add(1)
		<-release
	})
	got, err := r.u.Start(context.Background())
	if err != nil || got.Build != 11 {
		t.Fatalf("start %v %v", got, err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for gated.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the update never reached the gate")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if r.program(t) != "new bonfire" {
		t.Fatal("the gate came before the new build was in place")
	}
	select {
	case <-r.stopped:
		t.Fatal("restarted before the gate opened")
	case <-time.After(200 * time.Millisecond):
	}
	if Updated() {
		t.Fatal("marked updated before the gate opened")
	}
	close(release)
	select {
	case <-r.stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("did not restart after the gate opened")
	}

	// On the machine: no wait.
	updated.Store(false)
	r2 := newUpdateRig(t, "linux")
	r2.u.SetRestartGate(func(context.Context) { t.Error("bonfire update waited for the gate") })
	if _, err := r2.u.CheckNow(context.Background()); err != nil {
		t.Fatal(err)
	}
	<-r2.stopped
}
