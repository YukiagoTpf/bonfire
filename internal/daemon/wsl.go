package daemon

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/YukiagoTpf/bonfire/internal/dist"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/sysproc"
)

// Follow mode timing (docs/architecture.md §12.2).
const (
	wslCheckEvery = 30 * time.Second
	// After an environment daemon ends, wait before starting another: long
	// enough after an idle exit for the distribution to stop.
	wslRetryAfter = time.Minute
	wslIdleRest   = 2 * time.Minute
)

// WSLList is the file naming the distributions this machine follows,
// written by `bonfire wsl install`.
func WSLList(home string) string { return filepath.Join(home, "wsl.json") }

// WSLEnvID is the environment id of a distribution.
func WSLEnvID(distro string) string { return "wsl:" + distro }

// WSL follows WSL distributions (docs/architecture.md §12.2): while one is
// running and the hub is connected, a bonfire inside it serves the
// distribution as another environment of this machine over its stdin and
// stdout (docs/protocol.md §11.4). A nil *WSL follows nothing.
type WSL struct {
	home string
	log  *slog.Logger
	// Replaceable in tests.
	running func(ctx context.Context) ([]string, error)
	spawn   func(ctx context.Context, distro, envID string) (*envProcess, error)
	every   time.Duration
	now     func() time.Time

	mu      sync.Mutex
	envs    map[string]*remoteEnv // by env id
	up      Uplink
	cursors []*pb.ItemCursor
	stop    context.CancelFunc
	idle    chan struct{} // closed when the follow loop has ended
}

// envProcess is a running environment daemon.
type envProcess struct {
	stdout io.ReadCloser
	stdin  io.WriteCloser
	wait   func() error
}

// NewWSL follows the distributions listed in home.
func NewWSL(home string, log *slog.Logger) *WSL {
	if log == nil {
		log = slog.Default()
	}
	w := &WSL{home: home, log: log, running: runningDistros, every: wslCheckEvery, now: time.Now, envs: map[string]*remoteEnv{}}
	w.spawn = w.spawnWSL
	return w
}

// followed reads the list of distributions.
func (w *WSL) followed() []string {
	l, err := WSLFollowed(w.home)
	if err != nil {
		w.log.Warn("unreadable WSL list", "path", WSLList(w.home), "err", err)
	}
	return l
}

type wslList struct {
	Distros []string `json:"distros"`
}

// WSLFollowed lists the distributions this machine follows.
func WSLFollowed(home string) ([]string, error) {
	b, err := os.ReadFile(WSLList(home))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var l wslList
	if err := json.Unmarshal(b, &l); err != nil {
		return nil, err
	}
	return l.Distros, nil
}

// SetWSLFollowed adds a distribution to the list or removes it. The daemon
// picks the change up at its next look.
func SetWSLFollowed(home, distro string, follow bool) error {
	l, err := WSLFollowed(home)
	if err != nil {
		return err
	}
	l = slices.DeleteFunc(l, func(d string) bool { return strings.EqualFold(d, distro) })
	if follow {
		l = append(l, distro)
	}
	b, err := json.MarshalIndent(wslList{Distros: l}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	return os.WriteFile(WSLList(home), append(b, '\n'), 0o600)
}

// sync makes the environments match the list; it returns what to tell the
// hub about distributions added or dropped since the last look.
func (w *WSL) sync() (news []*pb.Envelope, dropped []*remoteEnv) {
	want := w.followed()
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, d := range want {
		id := WSLEnvID(d)
		if w.envs[id] == nil {
			r := &remoteEnv{id: id, distro: d, w: w, ixs: map[string]bool{}}
			w.envs[id] = r
			news = append(news, envUpdate(r.sleeping()))
		}
	}
	for id, r := range w.envs {
		if !slices.Contains(want, r.distro) {
			delete(w.envs, id)
			dropped = append(dropped, r)
		}
	}
	return news, dropped
}

// infos lists the distributions for the hello: asleep until their daemon
// says otherwise.
func (w *WSL) infos() []*pb.EnvInfo {
	if w == nil {
		return nil
	}
	w.sync()
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []*pb.EnvInfo
	for _, r := range w.envs {
		out = append(out, r.sleeping())
	}
	slices.SortFunc(out, func(a, b *pb.EnvInfo) int { return strings.Compare(a.EnvId, b.EnvId) })
	return out
}

// attach starts following for one hub connection.
func (w *WSL) attach(ctx context.Context, up Uplink, cursors []*pb.ItemCursor) {
	if w == nil {
		return
	}
	ctx, stop := context.WithCancel(ctx)
	idle := make(chan struct{})
	w.mu.Lock()
	w.up, w.cursors, w.stop, w.idle = up, cursors, stop, idle
	w.mu.Unlock()
	go func() {
		defer close(idle)
		w.follow(ctx)
	}()
}

// detach stops following; the environment daemons end with the
// connection, and the next one starts them again.
func (w *WSL) detach(context.Context) {
	if w == nil {
		return
	}
	w.mu.Lock()
	stop, idle := w.stop, w.idle
	w.up, w.stop, w.idle = nil, nil, nil
	w.mu.Unlock()
	if stop != nil {
		stop()
		<-idle
	}
}

func (w *WSL) uplink() Uplink {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.up
}

func (w *WSL) follow(ctx context.Context) {
	var procs sync.WaitGroup
	defer procs.Wait()
	t := time.NewTicker(w.every)
	defer t.Stop()
	for {
		w.check(ctx, &procs)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// check starts an environment daemon in every followed distribution that
// is running and has none.
func (w *WSL) check(ctx context.Context, procs *sync.WaitGroup) {
	news, dropped := w.sync()
	if up := w.uplink(); up != nil {
		for _, ev := range news {
			up.Notify(ctx, ev)
		}
	}
	for _, r := range dropped {
		r.stop()
	}
	w.mu.Lock()
	envs := make([]*remoteEnv, 0, len(w.envs))
	for _, r := range w.envs {
		envs = append(envs, r)
	}
	w.mu.Unlock()
	if len(envs) == 0 {
		return
	}
	running, err := w.running(ctx)
	if err != nil {
		w.log.Warn("cannot list running WSL distributions", "err", err)
		return
	}
	for _, r := range envs {
		if slices.ContainsFunc(running, func(d string) bool { return strings.EqualFold(d, r.distro) }) && r.due(w.now()) {
			procs.Add(1)
			go func() {
				defer procs.Done()
				r.run(ctx)
			}()
		}
	}
}

// route is the remote environment with this id, or nil.
func (w *WSL) route(envID string) *remoteEnv {
	if w == nil || envID == "" {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.envs[envID]
}

// owner is the remote environment that opened a card, or nil.
func (w *WSL) owner(ixID string) *remoteEnv {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	envs := make([]*remoteEnv, 0, len(w.envs))
	for _, r := range w.envs {
		envs = append(envs, r)
	}
	w.mu.Unlock()
	for _, r := range envs {
		if r.has(ixID) {
			return r
		}
	}
	return nil
}

// remoteEnv is one distribution's environment, served by a bonfire inside
// it.
type remoteEnv struct {
	id, distro string
	w          *WSL

	mu      sync.Mutex
	running bool            // a process is up or starting
	conn    *protocol.Conn  // after its hello
	pending *protocol.Conn  // before it
	ixs     map[string]bool // its open cards
	next    time.Time       // no new process before
	cancel  context.CancelFunc
}

func (r *remoteEnv) sleeping() *pb.EnvInfo {
	return &pb.EnvInfo{EnvId: r.id, Name: "WSL " + r.distro, Os: "linux", HostKind: "herdr", Status: pb.EnvStatus_ENV_STATUS_SLEEPING}
}

func envUpdate(info *pb.EnvInfo) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_EnvUpdate{EnvUpdate: &pb.EnvUpdate{Env: info}}}
}

// due claims the right to start a process now.
func (r *remoteEnv) due(now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.running || now.Before(r.next) {
		return false
	}
	r.running = true
	return true
}

func (r *remoteEnv) has(ixID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ixs[ixID]
}

// run starts the environment daemon and serves it until it ends.
func (r *remoteEnv) run(ctx context.Context) {
	log := r.w.log.With("env", r.id)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	p, err := r.w.spawn(ctx, r.distro, r.id)
	if err != nil {
		log.Warn("cannot start the WSL environment", "err", err)
		r.ended(wslRetryAfter)
		return
	}
	conn := protocol.NewConn(protocol.NewStream(p.stdout, p.stdin, p.stdin), r, log)
	r.mu.Lock()
	r.pending, r.cancel = conn, cancel
	r.mu.Unlock()
	log.Info("WSL environment starting")
	conn.Run(ctx)
	conn.Close("done")
	p.stdin.Close()
	err = p.wait()
	log.Info("WSL environment ended", "err", err)
	switch {
	case ctx.Err() != nil:
		// The hub connection ended (or the distribution is no longer
		// followed): start again as soon as it is back.
		r.ended(0)
	case err == nil:
		r.ended(wslIdleRest) // exited on its own: let the distribution stop
	default:
		r.ended(wslRetryAfter)
	}
}

// stop ends the process (the distribution is no longer followed).
func (r *remoteEnv) stop() {
	r.mu.Lock()
	cancel := r.cancel
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// ended tells the hub the environment sleeps: its sessions and cards are
// gone with it. No new process starts for rest.
func (r *remoteEnv) ended(rest time.Duration) {
	r.mu.Lock()
	r.running, r.conn, r.pending, r.cancel = false, nil, nil, nil
	r.next = r.w.now().Add(rest)
	ixs := r.ixs
	r.ixs = map[string]bool{}
	r.mu.Unlock()
	up := r.w.uplink()
	if up == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), notifyTimeout)
	defer cancel()
	up.Notify(ctx, envUpdate(r.sleeping()))
	up.Notify(ctx, &pb.Envelope{Body: &pb.Envelope_SessionsReport{SessionsReport: &pb.SessionsReport{EnvId: r.id}}})
	for id := range ixs {
		up.Notify(ctx, &pb.Envelope{Body: &pb.Envelope_InteractionClosed{InteractionClosed: &pb.InteractionClosed{
			EnvId: r.id, InteractionId: id, Reason: pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_SESSION_GONE,
		}}})
	}
}

// call forwards a request from the hub.
func (r *remoteEnv) call(ctx context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	r.mu.Lock()
	c := r.conn
	r.mu.Unlock()
	if c == nil {
		return nil, protocol.Errorf(protocol.CodeEnvOffline, "WSL %s is asleep", r.distro)
	}
	return c.Call(ctx, req)
}

// notify forwards an event from the hub.
func (r *remoteEnv) notify(ctx context.Context, ev *pb.Envelope) {
	r.mu.Lock()
	c := r.conn
	r.mu.Unlock()
	if c != nil {
		c.Notify(ctx, ev)
	}
}

// HandleRequest answers the environment daemon's hello with the hub's
// cursors for it.
func (r *remoteEnv) HandleRequest(ctx context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	if req.GetDaemonHello() == nil {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "unsupported request")
	}
	r.w.mu.Lock()
	var cursors []*pb.ItemCursor
	for _, c := range r.w.cursors {
		if c.GetEnvId() == r.id {
			cursors = append(cursors, c)
		}
	}
	r.w.mu.Unlock()
	r.mu.Lock()
	r.conn = r.pending
	r.mu.Unlock()
	r.w.log.Info("WSL environment up", "env", r.id, "version", req.GetDaemonHello().GetDaemonVersion())
	return &pb.Envelope{Body: &pb.Envelope_DaemonWelcome{DaemonWelcome: &pb.DaemonWelcome{Cursors: cursors}}}, nil
}

// HandleEvent passes the environment's reports on to the hub, noting
// which cards are its.
func (r *remoteEnv) HandleEvent(ctx context.Context, ev *pb.Envelope) {
	if id := envOf(ev); id != "" && id != r.id {
		r.w.log.Warn("dropping an event for another environment", "env", r.id, "for", id)
		return
	}
	if u := ev.GetEnvUpdate(); u != nil && u.GetEnv().GetEnvId() != r.id {
		return
	}
	r.mu.Lock()
	if o := ev.GetInteractionOpened(); o != nil {
		r.ixs[o.GetInteraction().GetId()] = true
	}
	if c := ev.GetInteractionClosed(); c != nil {
		delete(r.ixs, c.GetInteractionId())
	}
	r.mu.Unlock()
	if up := r.w.uplink(); up != nil {
		up.Notify(ctx, ev)
	}
}

// --- wsl.exe

// runningDistros asks wsl.exe which distributions are running.
func runningDistros(ctx context.Context) ([]string, error) {
	cmd := exec.CommandContext(ctx, "wsl.exe", "--list", "--running", "--quiet")
	cmd.Env = append(os.Environ(), "WSL_UTF8=1")
	sysproc.HideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		// With nothing running, wsl.exe says so and exits non-zero.
		if len(bytes.TrimSpace(out)) == 0 {
			return nil, nil
		}
		return nil, err
	}
	return parseDistros(out), nil
}

// parseDistros reads wsl.exe's list, in UTF-8 or (older versions) UTF-16.
func parseDistros(out []byte) []string {
	if len(out) >= 2 && (out[1] == 0 || out[0] == 0xFF && out[1] == 0xFE) {
		u := make([]uint16, len(out)/2)
		for i := range u {
			u[i] = uint16(out[2*i]) | uint16(out[2*i+1])<<8
		}
		out = []byte(string(utf16.Decode(u)))
	}
	var names []string
	for _, l := range strings.Split(string(out), "\n") {
		l = strings.TrimSpace(strings.TrimPrefix(l, "\ufeff"))
		if l != "" {
			names = append(names, l)
		}
	}
	return names
}

// WSLInstallScript copies bonfire from stdin into a distribution, through
// stdin so no paths need translating between Windows and WSL.
const WSLInstallScript = "mkdir -p $HOME/.bonfire/bin && cat > $HOME/.bonfire/bin/bonfire.new && " +
	"chmod 755 $HOME/.bonfire/bin/bonfire.new && mv -f $HOME/.bonfire/bin/bonfire.new $HOME/.bonfire/bin/bonfire"

// syncLinux copies the Linux build kept beside this program into a
// running distribution when its copy differs: an update brought a new one
// (docs/architecture.md §14.2).
func (w *WSL) syncLinux(ctx context.Context, distro string) {
	src := filepath.Join(w.home, "bin", "bonfire-linux")
	want, err := dist.FileSHA256(src)
	if err != nil {
		return // none kept
	}
	sum := exec.CommandContext(ctx, "wsl.exe", "-d", distro, "-e", "sh", "-c", "sha256sum $HOME/.bonfire/bin/bonfire 2>/dev/null | cut -c1-64")
	sysproc.HideWindow(sum)
	if out, err := sum.Output(); err == nil && strings.TrimSpace(string(out)) == want {
		return
	}
	f, err := os.Open(src)
	if err != nil {
		return
	}
	defer f.Close()
	cp := exec.CommandContext(ctx, "wsl.exe", "-d", distro, "-e", "sh", "-c", WSLInstallScript)
	cp.Env = append(os.Environ(), "WSL_UTF8=1")
	cp.Stdin = f
	sysproc.HideWindow(cp)
	if out, err := cp.CombinedOutput(); err != nil {
		w.log.Warn("copying the new bonfire into WSL failed", "distro", distro, "err", err, "out", strings.TrimSpace(string(out)))
		return
	}
	w.log.Info("copied the new bonfire into WSL", "distro", distro)
}

// spawnWSL starts `bonfire env --stdio` inside a distribution, through a
// login shell so its PATH is the user's.
func (w *WSL) spawnWSL(ctx context.Context, distro, envID string) (*envProcess, error) {
	w.syncLinux(ctx, distro)
	cmd := exec.CommandContext(ctx, "wsl.exe", "-d", distro, "-e", "sh", "-lc",
		"exec $HOME/.bonfire/bin/bonfire env --stdio --id $0", envID)
	cmd.Env = append(os.Environ(), "WSL_UTF8=1") // its own warnings, readable
	sysproc.HideWindow(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	// Its log goes into ours.
	go func() {
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
			w.log.Info("wsl: "+sc.Text(), "distro", distro)
		}
	}()
	return &envProcess{stdout: stdout, stdin: stdin, wait: cmd.Wait}, nil
}
