package daemon

import (
	"bufio"
	"context"
	"io"
	"log/slog"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/pluginstore"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Follow timing (docs/architecture.md §5.7, §12.2).
const (
	remoteCheckEvery = 30 * time.Second
	// After an environment's process ends, wait before starting another:
	// long enough after an idle exit for a WSL distribution to stop.
	remoteRetryAfter = time.Minute
	remoteIdleRest   = 2 * time.Minute
)

// Remotes are the environments of this machine that other processes serve
// over their stdin and stdout (docs/protocol.md §11.4): WSL distributions
// (docs/architecture.md §12.2) and plugins (§5.7). While the hub is
// connected each one runs in its own process; it ends with the connection
// and the next one starts it again. A nil *Remotes serves none.
type Remotes struct {
	home    string
	wsl     bool     // follow the distributions listed in home
	plugins []Plugin // the valid ones from the configuration
	policy  Policy   // applied to requests for plugins
	log     *slog.Logger
	// Replaceable in tests.
	running func(ctx context.Context) ([]string, error)
	spawn   func(ctx context.Context, r *remoteEnv) (*envProcess, error)
	every   time.Duration
	now     func() time.Time

	mu      sync.Mutex
	envs    map[string]*remoteEnv // by env id
	up      Uplink
	cursors []*pb.ItemCursor
	stop    context.CancelFunc
	idle    chan struct{} // closed when the follow loop has ended
}

// envProcess is a running environment's process.
type envProcess struct {
	stdout io.ReadCloser
	stdin  io.WriteCloser
	wait   func() error
}

// NewRemotes serves the WSL distributions listed in home when wsl is set,
// and the plugins cfg names.
func NewRemotes(home string, wsl bool, cfg *Config, log *slog.Logger) *Remotes {
	if log == nil {
		log = slog.Default()
	}
	w := &Remotes{home: home, wsl: wsl, policy: cfg.Policy, log: log, running: runningDistros, every: remoteCheckEvery, now: time.Now, envs: map[string]*remoteEnv{}}
	w.spawn = w.spawnEnv
	for _, p := range cfg.Plugins {
		if err := p.check(); err != nil {
			log.Warn("skipping a plugin", "name", p.Name, "err", err)
			continue
		}
		if slices.ContainsFunc(w.plugins, func(q Plugin) bool { return q.Name == p.Name }) {
			log.Warn("skipping a plugin named twice", "name", p.Name)
			continue
		}
		w.plugins = append(w.plugins, p)
	}
	if store, err := pluginstore.New(home); err == nil {
		installed, err := store.Installed()
		if err != nil {
			log.Warn("some installed environment plugins could not be loaded")
		}
		for _, p := range installed {
			if p.Manifest.ProvidesPoint("environment") && !slices.ContainsFunc(w.plugins, func(q Plugin) bool { return q.Name == p.ID }) {
				w.plugins = append(w.plugins, Plugin{Name: p.ID, installed: true})
			}
		}
	}
	return w
}

// sync makes the environments match what is to be served; it returns what
// to tell the hub about environments added or dropped since the last look.
func (w *Remotes) sync() (news []*pb.Envelope, dropped []*remoteEnv) {
	var want []*remoteEnv
	if w.wsl {
		for _, d := range w.followed() {
			want = append(want, &remoteEnv{id: WSLEnvID(d), distro: d})
		}
	}
	for i := range w.plugins {
		want = append(want, &remoteEnv{id: PluginEnvID(w.plugins[i].Name), plugin: &w.plugins[i]})
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, r := range want {
		if w.envs[r.id] == nil {
			r.w, r.ixs = w, map[string]string{}
			w.envs[r.id] = r
			news = append(news, envUpdate(r.sleeping()))
		}
	}
	for id, r := range w.envs {
		if !slices.ContainsFunc(want, func(n *remoteEnv) bool { return n.id == id }) {
			delete(w.envs, id)
			dropped = append(dropped, r)
		}
	}
	return news, dropped
}

// infos lists the environments for the hello: asleep until their process
// says otherwise.
func (w *Remotes) infos() []*pb.EnvInfo {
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
func (w *Remotes) attach(ctx context.Context, up Uplink, cursors []*pb.ItemCursor) {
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

// detach stops following; the processes end with the connection, and the
// next one starts them again.
func (w *Remotes) detach(context.Context) {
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

func (w *Remotes) uplink() Uplink {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.up
}

func (w *Remotes) follow(ctx context.Context) {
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

// check starts a process for every environment that has none and may run:
// a plugin always, a distribution while it is running.
func (w *Remotes) check(ctx context.Context, procs *sync.WaitGroup) {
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
	var running []string
	if slices.ContainsFunc(envs, func(r *remoteEnv) bool { return r.distro != "" }) {
		var err error
		if running, err = w.running(ctx); err != nil {
			w.log.Warn("cannot list running WSL distributions", "err", err)
		}
	}
	for _, r := range envs {
		up := r.plugin != nil || slices.ContainsFunc(running, func(d string) bool { return strings.EqualFold(d, r.distro) })
		if up && r.due(w.now()) {
			procs.Add(1)
			go func() {
				defer procs.Done()
				r.run(ctx)
			}()
		}
	}
}

// route is the remote environment with this id, or nil. An environment
// daemon's other environment (its headless runtime) goes to that daemon.
func (w *Remotes) route(envID string) *remoteEnv {
	if w == nil || envID == "" {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if r := w.envs[envID]; r != nil {
		return r
	}
	for _, r := range w.envs {
		if r.plugin == nil && r.owns(envID) {
			return r
		}
	}
	return nil
}

// owner is the remote environment that opened a card, or nil.
func (w *Remotes) owner(ixID string) *remoteEnv {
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

// spawnEnv starts the process that serves r.
func (w *Remotes) spawnEnv(ctx context.Context, r *remoteEnv) (*envProcess, error) {
	if r.plugin != nil {
		return w.spawnPlugin(ctx, r.plugin, r.id)
	}
	return w.spawnWSL(ctx, r.distro, r.id)
}

// start runs an environment's process; its stderr goes into our log,
// each line headed by who.
func (w *Remotes) start(cmd *exec.Cmd, who string) (*envProcess, error) {
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if who == "" {
		cmd.Stderr = io.Discard
		if err := cmd.Start(); err != nil {
			return nil, err
		}
		return &envProcess{stdout: stdout, stdin: stdin, wait: cmd.Wait}, nil
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go func() {
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
			w.log.Info(who + ": " + sc.Text())
		}
	}()
	return &envProcess{stdout: stdout, stdin: stdin, wait: cmd.Wait}, nil
}

// remoteEnv is one environment served by another process: a bonfire inside
// a WSL distribution, or a plugin.
type remoteEnv struct {
	id     string
	distro string  // a WSL distribution's,
	plugin *Plugin // or a plugin's
	w      *Remotes

	mu      sync.Mutex
	running bool              // a process is up or starting
	conn    *protocol.Conn    // after its hello
	pending *protocol.Conn    // before it
	ixs     map[string]string // its open cards, by the environment each is in
	// The other environments the same process serves (the headless
	// runtime beside a WSL herdr environment), by id, as last reported.
	extra  map[string]*pb.EnvInfo
	next   time.Time // no new process before
	cancel context.CancelFunc
	// The plugin announced a board in its hello (protocol.CapBoard).
	board bool
}

// String names the environment in logs and errors.
func (r *remoteEnv) String() string {
	if r.plugin != nil {
		return "plugin " + r.plugin.Name
	}
	return "WSL " + r.distro
}

func (r *remoteEnv) sleeping() *pb.EnvInfo {
	if r.plugin != nil {
		return &pb.EnvInfo{EnvId: r.id, Name: r.plugin.title(), Os: runtime.GOOS, Arch: runtime.GOARCH, HostKind: "plugin", Status: pb.EnvStatus_ENV_STATUS_SLEEPING}
	}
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
	_, ok := r.ixs[ixID]
	return ok
}

// owns reports whether an environment id is one this process serves: its
// own, or another environment of the same environment daemon.
func (r *remoteEnv) owns(id string) bool {
	if id == r.id || id == "" && r.plugin == nil {
		return true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.extra[id]
	return ok
}

// run starts the environment's process and serves it until it ends.
func (r *remoteEnv) run(ctx context.Context) {
	log := r.w.log.With("env", r.id)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	p, err := r.w.spawn(ctx, r)
	if err != nil {
		log.Warn("cannot start the environment", "err", err)
		r.ended(remoteRetryAfter)
		return
	}
	conn := protocol.NewConn(protocol.NewStream(p.stdout, p.stdin, p.stdin), r, log)
	r.mu.Lock()
	r.pending, r.cancel = conn, cancel
	r.mu.Unlock()
	log.Info("environment starting", "by", r.String())
	conn.Run(ctx)
	conn.Close("done")
	p.stdin.Close()
	err = p.wait()
	log.Info("environment ended", "by", r.String(), "err", err)
	switch {
	case ctx.Err() != nil:
		// The hub connection ended (or the environment is no longer
		// served): start again as soon as it is back.
		r.ended(0)
	case err == nil:
		r.ended(remoteIdleRest) // exited on its own: let a distribution stop
	default:
		r.ended(remoteRetryAfter)
	}
}

// stop ends the process (the environment is no longer served).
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
	r.ixs = map[string]string{}
	// The other environments stay its own while it sleeps, so that what
	// names them is answered "asleep" rather than looked up elsewhere.
	extra := r.extra
	r.mu.Unlock()
	up := r.w.uplink()
	if up == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), notifyTimeout)
	defer cancel()
	up.Notify(ctx, envUpdate(r.sleeping()))
	up.Notify(ctx, &pb.Envelope{Body: &pb.Envelope_SessionsReport{SessionsReport: &pb.SessionsReport{EnvId: r.id}}})
	for id, info := range extra {
		asleep := proto.CloneOf(info)
		asleep.Status = pb.EnvStatus_ENV_STATUS_SLEEPING
		up.Notify(ctx, envUpdate(asleep))
		up.Notify(ctx, &pb.Envelope{Body: &pb.Envelope_SessionsReport{SessionsReport: &pb.SessionsReport{EnvId: id}}})
	}
	for id, env := range ixs {
		up.Notify(ctx, &pb.Envelope{Body: &pb.Envelope_InteractionClosed{InteractionClosed: &pb.InteractionClosed{
			EnvId: env, InteractionId: id, Reason: pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_SESSION_GONE,
		}}})
	}
}

// call forwards a request from the hub. A plugin gets only what this
// machine's policy allows.
func (r *remoteEnv) call(ctx context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	if r.plugin != nil {
		if folderRequest(req) {
			return nil, protocol.Errorf(protocol.CodeUnsupported, "plugin environments cannot browse project folders")
		}
		if err := r.w.policy.allows(req); err != nil {
			return nil, err
		}
	}
	r.mu.Lock()
	c, board := r.conn, r.board
	r.mu.Unlock()
	if c == nil {
		return nil, protocol.Errorf(protocol.CodeEnvOffline, "%s is asleep", r)
	}
	if req.GetMoveCard() != nil && !board {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "%s has no board", r)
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

// HandleRequest answers the process's hello with the hub's cursors for its
// environment.
func (r *remoteEnv) HandleRequest(ctx context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	if req.GetTeamRequest() != nil {
		return r.forwardTeam(ctx, req)
	}
	if q := req.GetProjectContextRequest(); q != nil {
		return r.forwardLedger(ctx, q.GetEnvId(), req)
	}
	if q := req.GetReportGitCommits(); q != nil {
		return r.forwardLedger(ctx, q.GetEnvId(), req)
	}
	if q := req.GetRestoreDraft(); q != nil {
		if r.plugin != nil || !r.owns(q.GetEnvId()) {
			return nil, protocol.Errorf(protocol.CodeForbidden, "draft restore only for the environment's own sessions")
		}
		up, ok := r.w.uplink().(*connUplink)
		if !ok {
			return nil, protocol.Errorf(protocol.CodeDisconnected, "not connected to the hub")
		}
		return up.Call(ctx, req)
	}
	hello := req.GetDaemonHello()
	if hello == nil {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "unsupported request")
	}
	if hello.GetProtocolVersion() != protocol.Version {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "protocol version %d, want %d", hello.GetProtocolVersion(), protocol.Version)
	}
	// An environment daemon may serve its headless runtime beside
	// its own environment (docs/protocol.md §11.4); a plugin serves one.
	extra := map[string]*pb.EnvInfo{}
	if r.plugin == nil {
		for _, info := range hello.GetEnvs() {
			// Only an environment derived from this one.s id, so that it
			// cannot answer for an environment of the machine itself.
			if id := info.GetEnvId(); strings.HasPrefix(id, r.id+":") {
				extra[id] = proto.CloneOf(info)
			}
		}
	}
	r.w.mu.Lock()
	var cursors []*pb.ItemCursor
	for _, c := range r.w.cursors {
		if c.GetEnvId() == r.id || extra[c.GetEnvId()] != nil {
			cursors = append(cursors, c)
		}
	}
	r.w.mu.Unlock()
	r.mu.Lock()
	r.conn, r.extra = r.pending, extra
	r.board = r.plugin != nil && protocol.HasCap(hello.GetCapabilities(), protocol.CapBoard)
	r.mu.Unlock()
	r.w.log.Info("environment up", "env", r.id, "by", r.String(), "version", hello.GetDaemonVersion())
	welcome := &pb.DaemonWelcome{Cursors: cursors}
	if up, ok := r.w.uplink().(*connUplink); r.plugin == nil && ok {
		welcome.MachineId = up.machine
		if up.ledger != nil {
			welcome.Capabilities = append(welcome.Capabilities, protocol.CapLedger)
			if up.syncLedger {
				welcome.Capabilities = append(welcome.Capabilities, protocol.CapLedgerSync)
			}
		}
		if up.restoreDraft {
			welcome.Capabilities = append(welcome.Capabilities, protocol.CapRestoreDraft)
		}
	}
	return &pb.Envelope{Body: &pb.Envelope_DaemonWelcome{DaemonWelcome: welcome}}, nil
}

func (r *remoteEnv) forwardLedger(ctx context.Context, env string, req *pb.Envelope) (*pb.Envelope, error) {
	if r.plugin != nil || !r.owns(env) {
		return nil, protocol.Errorf(protocol.CodeForbidden, "ledger requests only for the environment's own repositories")
	}
	up, ok := r.w.uplink().(*connUplink)
	if !ok || !up.syncLedger {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "ledger sync is unavailable")
	}
	return up.Call(ctx, req)
}

// HandleEvent passes the environment's reports on to the hub, noting which
// cards are its. Reports for another environment are dropped; a plugin's
// must name its own.
func (r *remoteEnv) HandleEvent(ctx context.Context, ev *pb.Envelope) {
	if ev.GetPluginState() != nil {
		return // Only the machine's own plugin store reports this catalog.
	}
	id := envOf(ev)
	own := r.owns(id)
	if u := ev.GetEnvUpdate(); u != nil {
		id = u.GetEnv().GetEnvId()
		own = r.owns(id)
		if info := u.GetEnv(); r.plugin != nil && info != nil {
			info.Caps = slices.DeleteFunc(info.Caps, func(c string) bool { return c == protocol.EnvCapFolders })
		}
	}
	if !own {
		r.w.log.Warn("dropping an event for another environment", "env", r.id, "for", id)
		return
	}
	r.mu.Lock()
	if r.plugin != nil && !r.board {
		// A board needs the capability announced (docs/protocol.md
		// §11.11): without it, none is shown.
		withoutBoard(ev)
	}
	if o := ev.GetInteractionOpened(); o != nil {
		env := o.GetEnvId()
		if env == "" {
			env = r.id
		}
		r.ixs[o.GetInteraction().GetId()] = env
	}
	if u := ev.GetEnvUpdate(); u != nil && id != r.id {
		if r.extra == nil {
			r.extra = map[string]*pb.EnvInfo{}
		}
		r.extra[id] = proto.CloneOf(u.GetEnv())
	}
	if c := ev.GetInteractionClosed(); c != nil {
		delete(r.ixs, c.GetInteractionId())
	}
	r.mu.Unlock()
	if up := r.w.uplink(); up != nil {
		up.Notify(ctx, ev)
	}
}
