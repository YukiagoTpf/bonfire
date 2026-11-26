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
	"regexp"
	"runtime"
	"strconv"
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
	// waitIdle, when set, holds a planned restart until the headless
	// runtime's sessions are idle (SetRestartGate).
	waitIdle func(ctx context.Context)
	// life ends when the daemon stops (nil: never). An update the hub
	// asked for runs on it, and a restart is not arranged once it ended.
	life context.Context

	// gmu guards gateSkip and skipRequested: while a check waits in the
	// gate, closing gateSkip ends the wait and restarts now (`bonfire
	// update`); before it reaches the gate, skipRequested has it not wait.
	gmu           sync.Mutex
	gateSkip      chan struct{}
	skipRequested bool
	// gateClosed reports that what the gate waits on has shut down (the
	// runtime): a restart is not arranged then.
	gateClosed func() bool

	// mu is held by Check, and guards skippedHolders.
	mu                sync.Mutex
	missingHolderOnce sync.Once
	// skippedHolders are holder builds (platform → sha256) for another
	// protocol major, not downloaded again until the hub has another one.
	skippedHolders map[string]string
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

// Run checks a little after start and then every half hour. The holder
// comes at once if this daemon's protocol major has none (ensureHolder).
func (u *Updater) Run(ctx context.Context) {
	u.ensureHolder(ctx)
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

// ensureHolder fetches the holder builds right away when the holder for
// this daemon's protocol major is not installed: after an update to a
// build with a new major, sessions would otherwise have none until the
// first check, two minutes on. bonfire's own update keeps its pace.
func (u *Updater) ensureHolder(ctx context.Context) {
	if !u.CanUpdate() {
		return
	}
	dir := filepath.Dir(u.exe)
	if _, err := os.Stat(holderbin.InstalledPath(filepath.Dir(dir), holderprotocol.Version, u.goos)); err == nil {
		return
	}
	if !u.mu.TryLock() {
		return
	}
	defer u.mu.Unlock()
	u.refreshHolders(ctx, dir)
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
		ctx := u.life
		if ctx == nil {
			ctx = context.Background()
		}
		if msg, err := u.Check(ctx); err != nil {
			u.log.Warn("update failed", "err", err)
		} else {
			u.log.Info("update asked for by the hub", "result", msg)
		}
	}()
	return &pb.UpdateStarted{Build: rel.Build, Message: fmt.Sprintf("updating to build %d", rel.Build)}, nil
}

// SetRestartGate makes the periodic check and the hub's UpdateDaemon wait,
// once the new build is in place and before the daemon ends for it, until
// wait returns: the headless runtime's sessions have no running turn, open
// card or queued message, or its longest wait passed
// (runtimeenv.Env.WaitIdleForRestart). Without a runtime nothing waits.
func (u *Updater) SetRestartGate(wait func(ctx context.Context)) { u.waitIdle = wait }

// Check updates to the hub's newest build if it is newer than this one,
// and says what it did. The holder builds come after bonfire and never
// stand in its way (refreshHolders). The restart waits for the gate
// (SetRestartGate).
func (u *Updater) Check(ctx context.Context) (string, error) {
	return u.check(ctx, true)
}

// CheckNow is Check for `bonfire update` on the machine: the user asked for
// it there and then, so the restart does not wait for idle sessions. A
// check already waiting in the gate with the new build in place stops
// waiting and restarts now.
func (u *Updater) CheckNow(ctx context.Context) (string, error) {
	return u.check(ctx, false)
}

// errStopping is returned by a check whose gate ended because the daemon
// is stopping: the restart is not arranged.
var errStopping = errors.New("the daemon is stopping; the new build is in place and runs from the next start")

func (u *Updater) check(ctx context.Context, gate bool) (string, error) {
	if !u.mu.TryLock() {
		if !gate {
			u.gmu.Lock()
			skip := u.gateSkip
			u.gateSkip = nil
			u.gmu.Unlock()
			if skip != nil {
				close(skip)
				return "updated; restarting now without waiting for idle sessions", nil
			}
			// Still downloading or trying the new build: it restarts
			// without waiting when it gets there.
			u.gmu.Lock()
			u.skipRequested = true
			u.gmu.Unlock()
			return "an update is under way; it restarts without waiting for idle sessions", nil
		}
		return "an update is under way", nil
	}
	defer u.mu.Unlock()
	defer func() {
		// A request for this check only.
		u.gmu.Lock()
		u.skipRequested = false
		u.gmu.Unlock()
	}()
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
	if rel == nil || rel.Build <= u.build {
		u.refreshHolders(ctx, dir)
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
	// The release's holder builds, before the restart is arranged: the
	// new build's WSL environments start with the Linux holder already in
	// place. A holder for another protocol major waits for the new build,
	// which checks again a little after it starts.
	u.refreshHolders(ctx, dir)
	if gate && u.waitIdle != nil {
		// The new build is in place; the restart waits for idle sessions.
		if err := u.waitGate(ctx); err != nil {
			u.log.Info("not restarting into the new build", "build", rel.Build, "err", err)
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

// waitGate waits in the restart gate. It returns nil when the gate opened
// or `bonfire update` cut the wait short (CheckNow), and errStopping when
// the wait ended because ctx ended (the daemon's life, for the periodic
// check and the hub's UpdateDaemon): a daemon being stopped must not
// arrange its own restart.
func (u *Updater) waitGate(ctx context.Context) error {
	gctx, cancel := context.WithCancel(ctx)
	defer cancel()
	skip := make(chan struct{})
	u.gmu.Lock()
	if u.skipRequested {
		u.skipRequested = false
		u.gmu.Unlock()
		u.log.Info("bonfire update: restarting without waiting for idle sessions")
		return nil
	}
	u.gateSkip = skip
	u.gmu.Unlock()
	defer func() {
		u.gmu.Lock()
		if u.gateSkip == skip {
			u.gateSkip = nil
		}
		u.gmu.Unlock()
	}()
	done := make(chan struct{})
	go func() {
		defer close(done)
		u.waitIdle(gctx)
	}()
	select {
	case <-done:
	case <-skip:
		u.log.Info("bonfire update: restarting without waiting for idle sessions")
		return nil
	}
	if ctx.Err() != nil || (u.gateClosed != nil && u.gateClosed()) {
		return errStopping
	}
	return nil
}

// refreshHolders keeps the holder builds beside bonfire current: the
// native one, and on Windows the Linux one for WSL. It only logs what goes
// wrong (a hub without holder builds, a download that fails, a holder
// for another protocol major): bonfire's own update never waits on it.
func (u *Updater) refreshHolders(ctx context.Context, dir string) {
	if err := u.fetchAndInstallHolder(ctx, dir, u.goos, u.goarch); err != nil {
		u.log.Warn("holder update failed; carrying on with the installed one", "err", err)
	}
	if u.goos == "windows" {
		if err := u.fetchLinuxHolder(ctx, dir); err != nil {
			u.log.Warn("no Linux holder build for WSL with this update", "err", err)
		}
	}
}

func (u *Updater) fetchAndInstallHolder(ctx context.Context, dir, goos, goarch string) error {
	platform := dist.HolderPlatform(goos, goarch)
	rel, err := u.latestHolder(ctx, platform)
	if err != nil {
		return err
	}
	if rel == nil {
		u.missingHolderOnce.Do(func() {
			u.log.Info("hub has no holder build; continuing without it", "platform", platform)
		})
		return nil
	}
	home := filepath.Dir(dir)
	installed := holderbin.InstalledPath(home, holderprotocol.Version, goos)
	// The installed one stays when it is the hub's, or when the hub's is
	// older than this bonfire (olderThanThisBuild).
	if sum, sumErr := dist.FileSHA256(installed); sumErr == nil && (strings.EqualFold(sum, rel.SHA256) || u.olderThanThisBuild(rel)) {
		if err := holderbin.Cleanup(home, holderprotocol.Version, goos); err != nil {
			u.log.Warn("obsolete holder cleanup postponed", "err", err)
		}
		return nil
	}
	if strings.EqualFold(u.skippedHolders[platform], rel.SHA256) {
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
		var other *holderProtocolError
		if errors.As(err, &other) {
			// Installing it under this daemon's major would hand new
			// sessions a holder they cannot talk to; the bonfire build that
			// speaks its protocol installs it.
			if u.skippedHolders == nil {
				u.skippedHolders = make(map[string]string)
			}
			u.skippedHolders[platform] = rel.SHA256
			u.log.Info("not installing holder build for another protocol", "build", rel.Build, "protocol", other.got, "want", holderprotocol.Version)
			return nil
		}
		return fmt.Errorf("holder build %d does not run here: %w", rel.Build, err)
	}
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
	case http.StatusBadRequest:
		return nil, fmt.Errorf("hub said %s: %w", resp.Status, errUnknownPlatform)
	default:
		return nil, fmt.Errorf("hub said %s", resp.Status)
	}
	var rel release
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&rel); err != nil {
		return nil, err
	}
	return &rel, nil
}

// errUnknownPlatform is the hub's 400 for a platform it does not know.
var errUnknownPlatform = errors.New("the hub does not know this platform")

// latestHolder is latest for a holder platform. A hub from before holder
// distribution answers 400 for one (unknown platform): it has no holder
// build, the same as a 404.
func (u *Updater) latestHolder(ctx context.Context, platform string) (*release, error) {
	rel, err := u.latest(ctx, platform)
	if errors.Is(err, errUnknownPlatform) {
		return nil, nil
	}
	return rel, err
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

// olderThanThisBuild reports a holder build older than this bonfire: a
// machine that installed a newer dist by hand keeps that dist's holder
// instead of going back to the hub's. A holder that is not there is still
// installed from such a build, which speaks the same protocol.
func (u *Updater) olderThanThisBuild(rel *release) bool { return rel.Build < u.build }

// fetchLinuxHolder keeps the newest Linux holder build beside the program
// as holder-linux, for the WSL environments. This daemon cannot run it to
// check its protocol; WSLHolderInstallScript does, inside the distribution.
func (u *Updater) fetchLinuxHolder(ctx context.Context, dir string) error {
	platform := dist.HolderPlatform("linux", "amd64")
	rel, err := u.latestHolder(ctx, platform)
	if err != nil || rel == nil {
		return err
	}
	destination := filepath.Join(dir, "holder-linux")
	if sum, sumErr := dist.FileSHA256(destination); sumErr == nil && (strings.EqualFold(sum, rel.SHA256) || u.olderThanThisBuild(rel)) {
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

// tryRunHolder runs a holder build's -version and checks that it speaks
// this daemon's holder protocol.
func tryRunHolder(ctx context.Context, path string) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "-version")
	sysproc.HideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return err
	}
	return checkHolderVersion(string(out))
}

// holderVersionLine is what `bonfire-holder -version` prints:
// "bonfire-holder <version> (holder <version>, protocol <major>)".
var holderVersionLine = regexp.MustCompile(`^bonfire-holder \S+ \(holder \S+, protocol ([0-9]+)\)$`)

// holderProtocolError is a holder build for another protocol major.
type holderProtocolError struct{ got int }

func (e *holderProtocolError) Error() string {
	return fmt.Sprintf("it speaks holder protocol %d, this bonfire %d", e.got, holderprotocol.Version)
}

// checkHolderVersion reads a holder's -version output: the protocol major
// must be this daemon's exactly.
func checkHolderVersion(out string) error {
	line := strings.TrimSpace(out)
	m := holderVersionLine.FindStringSubmatch(line)
	if m == nil {
		return fmt.Errorf("it says %q", line)
	}
	major, err := strconv.Atoi(m[1])
	if err != nil {
		return fmt.Errorf("it says %q", line)
	}
	if major != holderprotocol.Version {
		return &holderProtocolError{got: major}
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
