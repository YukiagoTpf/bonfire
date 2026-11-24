package daemon

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/certpin"
	"github.com/YukiagoTpf/bonfire/internal/dist"
	"github.com/YukiagoTpf/bonfire/internal/holder/holderbin"
	holderprotocol "github.com/YukiagoTpf/bonfire/internal/holder/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/sysproc"
	"github.com/YukiagoTpf/bonfire/internal/version"
)

// Updating itself from the hub (docs/architecture.md §14.2).
const (
	updateFirst = 2 * time.Minute
	updateEvery = 30 * time.Minute
	maxBuild    = 256 << 20
	// ExitUpdated is the exit code once a new build is in place: the
	// service manager starts it (launchd keeps the daemon alive, systemd
	// restarts it on failure; on Windows the task is run again).
	ExitUpdated = 75
)

// TaskName is the scheduled task `bonfire install` makes on Windows.
const TaskName = "Bonfire"

// updated is set once a new build is in place and the daemon ends for it.
var updated atomic.Bool

// Updated reports whether the daemon ended to run a new build.
func Updated() bool { return updated.Load() }

// release is what the hub says about a build (docs/protocol.md §3.4).
type release struct {
	Build   int64  `json:"build"`
	Version string `json:"version"`
	Size    int64  `json:"size"`
	SHA256  string `json:"sha256"`
	// SHA256SUMS of the build's dist directory and its signature
	// (docs/deploy.md §8); a hub older than signed releases has neither.
	Sums    []byte `json:"sums"`
	SumsSig []byte `json:"sums_sig"`
}

// checkSigned checks that a release key this build trusts signed the
// SHA256SUMS that lists the build with the hash the hub gives, before
// anything is downloaded; fetch then checks the download against it.
func checkSigned(platform string, rel *release) error {
	if len(rel.Sums) == 0 || len(rel.SumsSig) == 0 {
		return fmt.Errorf("not updating to build %d: the hub gave it without a signature "+
			"(update firelink, then publish a signed release; docs/deploy.md §8)", rel.Build)
	}
	if err := dist.VerifyFile(rel.Sums, rel.SumsSig, dist.PlatformFile(platform), rel.SHA256); err != nil {
		return fmt.Errorf("not updating to build %d: %w", rel.Build, err)
	}
	return nil
}

// Updater keeps the installed bonfire and its holder builds current from the hub.
type Updater struct {
	creds  *Credentials
	log    *slog.Logger
	http   *http.Client
	goos   string
	goarch string
	build  int64
	// exe is the installed program (~/.bonfire/bin/bonfire), empty when
	// this process runs from elsewhere.
	exe string
	// tryRun checks that a downloaded build starts.
	tryRun func(ctx context.Context, path string) error
	// tryHolder checks the holder's protocol before installation.
	tryHolder func(ctx context.Context, path string) error
	// stop ends the daemon, after which the new build starts.
	stop func()

	mu                sync.Mutex
	missingHolderOnce sync.Once
}

// NewUpdater updates the program at home/bin when this process runs it.
func NewUpdater(creds *Credentials, home string, stop func(), log *slog.Logger) *Updater {
	u := &Updater{
		creds: creds, log: log, http: certpin.Client(creds.Pin), goos: runtime.GOOS, goarch: runtime.GOARCH,
		build: version.BuildNumber(), tryRun: tryRun, tryHolder: tryRunHolder, stop: stop,
	}
	name := "bonfire"
	if runtime.GOOS == "windows" {
		name = "bonfire.exe"
	}
	installed := filepath.Join(home, "bin", name)
	self, err := os.Executable()
	if err == nil {
		self, err = filepath.EvalSymlinks(self)
	}
	// On Windows the task runs bonfirew.exe, the windowless copy.
	for _, p := range []string{installed, filepath.Join(home, "bin", guiName)} {
		if want, werr := filepath.EvalSymlinks(p); err == nil && werr == nil && strings.EqualFold(self, want) {
			u.exe = installed
		}
	}
	return u
}

// guiName is the copy of bonfire.exe the Windows task runs without a
// console window (bonfire install).
const guiName = "bonfirew.exe"

// Run checks a little after start and then every half hour.
func (u *Updater) Run(ctx context.Context) {
	wait := updateFirst
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if msg, err := u.Check(ctx); err != nil {
			u.log.Info("update check failed", "err", err)
		} else {
			u.log.Debug("update check", "result", msg)
		}
		wait = updateEvery + time.Duration(rand.Int64N(int64(5*time.Minute)))
	}
}

// CanUpdate reports whether this process updates itself: a numbered build
// running as the installed program.
func (u *Updater) CanUpdate() bool { return u.build > 0 && u.exe != "" }

// Start answers the hub's UpdateDaemon: it looks for a newer build and,
// if there is one, updates to it in the background, as that takes a while.
func (u *Updater) Start(ctx context.Context) (*pb.UpdateStarted, error) {
	if !u.CanUpdate() {
		return nil, errors.New("this daemon does not update itself")
	}
	rel, err := u.latest(ctx, dist.Platform(u.goos, u.goarch))
	if err != nil {
		return nil, err
	}
	if rel == nil || rel.Build <= u.build {
		return &pb.UpdateStarted{Message: fmt.Sprintf("up to date (build %d)", u.build)}, nil
	}
	if err := checkSigned(dist.Platform(u.goos, u.goarch), rel); err != nil {
		return nil, err
	}
	go func() {
		if msg, err := u.Check(context.Background()); err != nil {
			u.log.Warn("update failed", "err", err)
		} else {
			u.log.Info("update asked for by the hub", "result", msg)
		}
	}()
	return &pb.UpdateStarted{Build: rel.Build, Message: fmt.Sprintf("updating to build %d", rel.Build)}, nil
}

// Check updates to the hub's newest build if it is newer than this one,
// and says what it did.
func (u *Updater) Check(ctx context.Context) (string, error) {
	if !u.mu.TryLock() {
		return "an update is under way", nil
	}
	defer u.mu.Unlock()
	if updated.Load() {
		return "updated; restarting", nil
	}
	if u.build == 0 {
		return "this is a local build; it does not update itself", nil
	}
	if !u.CanUpdate() {
		return "not running the installed program (bonfire install); not updating", nil
	}
	platform := dist.Platform(u.goos, u.goarch)
	rel, err := u.latest(ctx, platform)
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(u.exe)
	if err := u.fetchAndInstallHolder(ctx, dir, u.goos, u.goarch); err != nil {
		return "", err
	}
	if u.goos == "windows" {
		if err := u.fetchLinuxHolder(ctx, dir); err != nil {
			u.log.Warn("no Linux holder build for WSL with this update", "err", err)
		}
	}
	if rel == nil || rel.Build <= u.build {
		return fmt.Sprintf("up to date (build %d)", u.build), nil
	}
	ext := ""
	if u.goos == "windows" {
		ext = ".exe"
	}
	next := filepath.Join(dir, "bonfire.new"+ext)
	defer os.Remove(next)
	if err := u.fetch(ctx, platform, rel, next); err != nil {
		return "", err
	}
	if err := u.tryRun(ctx, next); err != nil {
		return "", fmt.Errorf("build %d does not run here: %w", rel.Build, err)
	}
	gui := filepath.Join(dir, guiName)
	guiNext := filepath.Join(dir, "bonfirew.new.exe")
	defer os.Remove(guiNext)
	if u.goos == "windows" {
		// The Linux build, for the WSL environments (WSL.syncLinux).
		if err := u.fetchLinux(ctx, dir); err != nil {
			u.log.Warn("no Linux build for WSL with this update", "err", err)
		}
		if _, err := os.Stat(gui); err == nil {
			if err := writeGUICopy(next, guiNext); err != nil {
				return "", err
			}
		}
	}
	if err := replace(u.exe, next); err != nil {
		return "", err
	}
	if _, err := os.Stat(guiNext); err == nil {
		if err := replace(gui, guiNext); err != nil {
			return "", err
		}
	}
	u.log.Info("updated; restarting into the new build", "from", version.Version, "to", rel.Version, "build", rel.Build)
	updated.Store(true)
	if err := beforeRestart(); err != nil {
		u.log.Warn("arranging the restart failed", "err", err)
	}
	go u.stop()
	return fmt.Sprintf("updated to build %d (%s); restarting", rel.Build, rel.Version), nil
}

func (u *Updater) fetchAndInstallHolder(ctx context.Context, dir, goos, goarch string) error {
	platform := dist.HolderPlatform(goos, goarch)
	rel, err := u.latest(ctx, platform)
	if err != nil {
		return err
	}
	if rel == nil {
		u.missingHolderOnce.Do(func() {
			u.log.Info("hub has no holder build; continuing without it", "platform", platform)
		})
		return nil
	}
	installed := holderbin.InstalledPath(filepath.Dir(dir), holderprotocol.Version, goos)
	if sum, sumErr := dist.FileSHA256(installed); sumErr == nil && strings.EqualFold(sum, rel.SHA256) {
		if err := holderbin.Cleanup(filepath.Dir(dir), holderprotocol.Version, goos); err != nil {
			u.log.Warn("obsolete holder cleanup postponed", "err", err)
		}
		return nil
	}
	ext := ""
	if goos == "windows" {
		ext = ".exe"
	}
	tmp := filepath.Join(dir, "holder.new"+ext)
	defer os.Remove(tmp)
	if err := u.fetch(ctx, platform, rel, tmp); err != nil {
		return err
	}
	check := u.tryHolder
	if check == nil {
		check = tryRunHolder
	}
	if err := check(ctx, tmp); err != nil {
		return fmt.Errorf("holder build %d does not run here: %w", rel.Build, err)
	}
	home := filepath.Dir(dir)
	if _, err := holderbin.Install(home, tmp, holderprotocol.Version, goos); err != nil {
		return err
	}
	if err := holderbin.Cleanup(home, holderprotocol.Version, goos); err != nil {
		u.log.Warn("obsolete holder cleanup postponed", "err", err)
	}
	return nil
}

func (u *Updater) get(ctx context.Context, path string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(u.creds.HubURL, "/")+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bonfire "+u.creds.Token)
	return u.http.Do(req)
}

// latest is the hub's newest build for a platform; nil if it has none.
func (u *Updater) latest(ctx context.Context, platform string) (*release, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	resp, err := u.get(ctx, "/v1/app/latest?platform="+url.QueryEscape(platform))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, nil
	default:
		return nil, fmt.Errorf("hub said %s", resp.Status)
	}
	var rel release
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&rel); err != nil {
		return nil, err
	}
	return &rel, nil
}

// fetch downloads a build to path and checks its signature, size and
// hash.
func (u *Updater) fetch(ctx context.Context, platform string, rel *release, path string) error {
	if rel.Size <= 0 || rel.Size > maxBuild || len(rel.SHA256) != sha256.Size*2 {
		return errors.New("the hub's release has no size or hash")
	}
	if err := checkSigned(platform, rel); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	resp, err := u.get(ctx, fmt.Sprintf("/v1/app/%s/%d/package", url.PathEscape(platform), rel.Build))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("downloading build %d: hub said %s", rel.Build, resp.Status)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, rel.Size+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if n != rel.Size || !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), rel.SHA256) {
		return fmt.Errorf("build %d came down damaged", rel.Build)
	}
	return nil
}

// fetchLinux keeps the newest Linux build beside the program as
// bonfire-linux, for the WSL environments.
func (u *Updater) fetchLinux(ctx context.Context, dir string) error {
	platform := dist.Platform("linux", "amd64")
	rel, err := u.latest(ctx, platform)
	if err != nil || rel == nil {
		return err
	}
	tmp := filepath.Join(dir, "bonfire-linux.new")
	defer os.Remove(tmp)
	if err := u.fetch(ctx, platform, rel, tmp); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, "bonfire-linux"))
}

func (u *Updater) fetchLinuxHolder(ctx context.Context, dir string) error {
	platform := dist.HolderPlatform("linux", "amd64")
	rel, err := u.latest(ctx, platform)
	if err != nil || rel == nil {
		return err
	}
	destination := filepath.Join(dir, "holder-linux")
	if sum, sumErr := dist.FileSHA256(destination); sumErr == nil && strings.EqualFold(sum, rel.SHA256) {
		return nil
	}
	tmp := filepath.Join(dir, "holder-linux.new")
	defer os.Remove(tmp)
	if err := u.fetch(ctx, platform, rel, tmp); err != nil {
		return err
	}
	if err := os.Remove(destination); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Rename(tmp, destination)
}

// UpdateResponse answers `bonfire update` on the daemon socket.
type UpdateResponse struct {
	Message string `json:"message,omitempty"`
	Error   string `json:"error,omitempty"`
}

// Update asks the daemon at socketPath to update now.
func Update(socketPath string) (*UpdateResponse, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	c, err := dialLocal(ctx, socketPath)
	cancel()
	if err != nil {
		return nil, errors.New("the bonfire daemon is not running")
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(20 * time.Minute))
	if err := writeJSON(c, map[string]string{"kind": "update"}); err != nil {
		return nil, err
	}
	line, err := bufio.NewReader(c).ReadBytes('\n')
	if err != nil {
		return nil, err
	}
	var resp UpdateResponse
	if err := json.Unmarshal(line, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// tryRun runs a build's `version`.
func tryRun(ctx context.Context, path string) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "version")
	sysproc.HideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return err
	}
	if !strings.HasPrefix(string(out), "bonfire ") {
		return fmt.Errorf("it says %q", strings.TrimSpace(string(out)))
	}
	return nil
}

func tryRunHolder(ctx context.Context, path string) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "-version")
	sysproc.HideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return err
	}
	want := fmt.Sprintf("protocol %d", holderprotocol.Version)
	if !strings.HasPrefix(string(out), "bonfire-holder ") || !strings.Contains(string(out), want) {
		return fmt.Errorf("it says %q", strings.TrimSpace(string(out)))
	}
	return nil
}

// writeGUICopy writes a Windows program as the windowless copy.
func writeGUICopy(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := dist.SetGUISubsystem(b); err != nil {
		return err
	}
	return os.WriteFile(dst, b, 0o755)
}

// replace puts next in place of the program, keeping the old one as .old
// to go back to by hand. A running program on Windows cannot be
// overwritten, only renamed.
func replace(exe, next string) error {
	old := exe + ".old"
	os.Remove(old)
	if err := os.Rename(exe, old); err != nil {
		return err
	}
	if err := os.Rename(next, exe); err != nil {
		os.Rename(old, exe)
		return err
	}
	return nil
}
