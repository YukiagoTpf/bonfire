// Package hubplugin supervises the subprocesses and their restricted RPC.
package hubplugin

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/pluginstore"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const (
	eventQueue    = 64
	maxRunning    = 64
	maxToolOutput = 64 << 10
)

var discardLog = slog.New(slog.DiscardHandler)

type timing struct {
	poll, handshake, ping, pingWait, retry, maxRetry, call time.Duration
}

type Host struct {
	store  *pluginstore.Store
	notify func(context.Context, *pb.HubPluginNotify) error
	spawn  func(context.Context, *pluginstore.Installed) (protocol.Transport, error)
	timing timing

	mu      sync.RWMutex
	workers map[string]*worker
	rates   map[string]notifyWindow
	rev     atomic.Uint64
}

type notifyWindow struct {
	since time.Time
	count int
}

type worker struct {
	revision string
	cancel   context.CancelFunc
	done     chan struct{}
	current  atomic.Pointer[Instance]
	state    atomic.Int32
	dropped  atomic.Uint64
}

const (
	starting int32 = iota
	running
	backoff
)

func New(store *pluginstore.Store, notify func(context.Context, *pb.HubPluginNotify) error) *Host {
	h := &Host{store: store, notify: notify, workers: make(map[string]*worker),
		rates:  make(map[string]notifyWindow),
		timing: timing{time.Second, 15 * time.Second, 30 * time.Second, 5 * time.Second, 2 * time.Second, 5 * time.Minute, protocol.HubPluginCallTimeout}}
	h.spawn = h.launch
	return h
}

func (h *Host) Revision() uint64 { return h.rev.Load() }

func (h *Host) Status(id string) (string, uint64) {
	h.mu.RLock()
	w := h.workers[id]
	h.mu.RUnlock()
	if w == nil {
		return "stopped", 0
	}
	return [...]string{"starting", "running", "backoff"}[w.state.Load()], w.dropped.Load()
}

func (h *Host) Run(ctx context.Context) {
	ticker := time.NewTicker(h.timing.poll)
	defer ticker.Stop()
	first, last := true, ""
	var desired []*pluginstore.Installed
	for ctx.Err() == nil {
		if rev := h.store.Revision(); first || rev != last {
			desired, _ = h.store.Installed()
			first, last = false, rev
		}
		h.reconcile(ctx, desired)
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
	h.mu.Lock()
	var done []chan struct{}
	for _, w := range h.workers {
		w.cancel()
		done = append(done, w.done)
	}
	h.mu.Unlock()
	for _, ch := range done {
		<-ch
	}
}

func (h *Host) reconcile(ctx context.Context, installed []*pluginstore.Installed) {
	wanted := make(map[string]string)
	for _, p := range installed {
		wanted[p.ID] = p.RuntimeRevision()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, w := range h.workers {
		select {
		case <-w.done:
			delete(h.workers, id)
		default:
			if wanted[id] != w.revision {
				w.cancel()
			}
		}
		if wanted[id] == "" {
			delete(h.rates, id)
		}
	}
	for _, p := range installed {
		if len(h.workers) >= maxRunning || h.workers[p.ID] != nil {
			continue
		}
		life, cancel := context.WithCancel(ctx)
		w := &worker{revision: wanted[p.ID], cancel: cancel, done: make(chan struct{})}
		h.workers[p.ID] = w
		h.rev.Add(1)
		go h.supervise(life, w, p)
	}
}

func (h *Host) supervise(ctx context.Context, w *worker, p *pluginstore.Installed) {
	defer close(w.done)
	delay := h.timing.retry
	for ctx.Err() == nil {
		w.state.Store(starting)
		h.rev.Add(1)
		start := time.Now()
		h.runOnce(ctx, w, p)
		if ctx.Err() != nil {
			return
		}
		if time.Since(start) >= 10*h.timing.ping {
			delay = h.timing.retry
		}
		w.state.Store(backoff)
		h.rev.Add(1)
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
			delay = min(2*delay, h.timing.maxRetry)
		}
	}
}

type Instance struct {
	ctx         context.Context
	host        *Host
	plugin      *pluginstore.Installed
	worker      *worker
	readyAt     time.Time
	token       string
	conn        *protocol.Conn
	events      chan *pb.Envelope
	invocations chan struct{}
}

func (h *Host) runOnce(ctx context.Context, w *worker, p *pluginstore.Installed) {
	life, cancel := context.WithCancel(ctx)
	defer cancel()
	config, err := p.ConfigValues()
	if err != nil {
		return
	}
	t, err := h.spawn(life, p)
	if err != nil {
		return
	}
	defer func() {
		cancel()
		t.Close("hub plugin stopped")
		if process, ok := t.(*processStream); ok {
			<-process.done
		}
	}()
	s := &Instance{ctx: life, host: h, plugin: p, worker: w, token: rand.Text(), events: make(chan *pb.Envelope, eventQueue),
		invocations: make(chan struct{}, 16)}
	start, stop := context.WithTimeout(life, h.timing.handshake)
	err = s.handshake(start, t, config)
	stop()
	if err != nil {
		return
	}
	s.conn = protocol.NewConn(t, s, discardLog)
	done := make(chan struct{})
	go func() { defer close(done); _ = s.conn.Run(life) }()
	emitDone := make(chan struct{})
	go func() { defer close(emitDone); s.writeEvents() }()
	s.readyAt = time.Now()
	w.current.Store(s)
	w.state.Store(running)
	h.rev.Add(1)
	s.monitor(h.timing)
	w.current.Store(nil)
	cancel()
	s.conn.Close("hub plugin stopped")
	<-done
	<-emitDone
}

func (s *Instance) handshake(ctx context.Context, t protocol.Transport, config map[string]string) error {
	b, err := t.ReadFrame(ctx)
	if err != nil {
		return err
	}
	var req pb.Envelope
	if len(b) > 4096 || proto.Unmarshal(b, &req) != nil || req.GetId() == 0 ||
		req.GetReplyTo() != 0 || req.GetV() != protocol.Version ||
		req.GetHubPluginHello().GetProtocolVersion() != protocol.Version {
		return errors.New("invalid hub plugin hello")
	}
	reply := &pb.Envelope{V: protocol.Version, ReplyTo: req.Id, Body: &pb.Envelope_HubPluginWelcome{
		HubPluginWelcome: &pb.HubPluginWelcome{PluginId: s.plugin.ID, Token: s.token,
			Permissions: s.plugin.Manifest.Permissions, Config: config},
	}}
	b, err = proto.Marshal(reply)
	if err != nil || len(b) > protocol.MaxPluginStateBytes {
		return errors.New("invalid hub plugin welcome")
	}
	return t.WriteFrame(ctx, b)
}

func (s *Instance) monitor(t timing) {
	ticker := time.NewTicker(t.ping)
	defer ticker.Stop()
	misses := 0
	for misses < 3 {
		select {
		case <-s.ctx.Done():
			return
		case <-s.conn.Done():
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(s.ctx, t.pingWait)
			reply, err := s.conn.Call(ctx, &pb.Envelope{Body: &pb.Envelope_HubPluginPing{HubPluginPing: &pb.HubPluginPing{}}})
			cancel()
			if err == nil && reply.GetOk() != nil {
				misses = 0
			} else {
				misses++
			}
		}
	}
}

func (s *Instance) allowed(token, permission string) bool {
	return s.ctx.Err() == nil && subtle.ConstantTimeCompare([]byte(token), []byte(s.token)) == 1 &&
		slices.Contains(s.plugin.Manifest.Permissions, permission)
}

func (s *Instance) HandleRequest(ctx context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	q := req.GetHubPluginNotify()
	if q == nil || !s.allowed(q.GetToken(), "notify") || !s.plugin.Manifest.ProvidesPoint("notify") {
		return nil, protocol.Errorf(protocol.CodeForbidden, "plugin operation not granted")
	}
	if !s.host.takeNotification(s.plugin.ID) {
		return nil, protocol.Errorf(protocol.CodeRateLimited, "plugin notification limit reached")
	}
	if s.host.notify == nil {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "push notifications are unavailable")
	}
	if err := s.host.notify(ctx, q); err != nil {
		return nil, err
	}
	return nil, nil
}

func (s *Instance) HandleEvent(context.Context, *pb.Envelope) {}

func (h *Host) takeNotification(id string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	w := h.rates[id]
	if now := time.Now(); now.Sub(w.since) >= time.Minute {
		w = notifyWindow{since: now}
	}
	if w.count >= 6 {
		return false
	}
	w.count++
	h.rates[id] = w
	return true
}

// Emit never waits on a process. Callers may hold the hub's fleet lock.
func (h *Host) Emit(event *pb.HubPluginEvent) {
	h.emit(event, nil, time.Time{})
}

func (h *Host) EmitFleet(fleet, withLedger *pb.FleetUpdate) {
	h.emit(&pb.HubPluginEvent{Event: &pb.HubPluginEvent_Fleet{Fleet: fleet}},
		&pb.HubPluginEvent{Event: &pb.HubPluginEvent_Fleet{Fleet: withLedger}}, time.Time{})
}

// EmitObserved publishes delayed events only to processes that were already
// connected when the underlying change happened.
func (h *Host) EmitObserved(event *pb.HubPluginEvent, observedAt time.Time) {
	h.emit(event, nil, observedAt)
}

func (h *Host) HasEventSubscribers() bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, w := range h.workers {
		if s := w.current.Load(); s != nil && s.receivesEvents() {
			return true
		}
	}
	return false
}

func (s *Instance) receivesEvents() bool {
	return s.ctx.Err() == nil && s.plugin.Manifest.ProvidesPoint("events") &&
		slices.Contains(s.plugin.Manifest.Permissions, "fleet.read")
}

func (h *Host) emit(event, privileged *pb.HubPluginEvent, observedAt time.Time) {
	if h == nil {
		return
	}
	env := &pb.Envelope{Body: &pb.Envelope_HubPluginEvent{HubPluginEvent: event}}
	extra := &pb.Envelope{Body: &pb.Envelope_HubPluginEvent{HubPluginEvent: privileged}}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, w := range h.workers {
		s := w.current.Load()
		if s == nil || !s.receivesEvents() || !observedAt.IsZero() && s.readyAt.After(observedAt) {
			continue
		}
		item := env
		if privileged != nil && slices.Contains(s.plugin.Manifest.Permissions, "ledger.read") {
			item = extra
		}
		select {
		case s.events <- item:
		default:
			w.dropped.Add(1)
			h.rev.Add(1)
		}
	}
}

func (s *Instance) writeEvents() {
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.conn.Done():
			return
		case ev := <-s.events:
			if proto.Size(ev) > protocol.MaxPluginStateBytes {
				s.worker.dropped.Add(1)
				s.host.rev.Add(1)
				continue
			}
			ctx, cancel := context.WithTimeout(s.ctx, protocol.HubPluginCallTimeout)
			err := s.conn.Notify(ctx, ev)
			cancel()
			if err != nil {
				s.conn.Close("event delivery failed")
				return
			}
		}
	}
}

func (h *Host) Find(plugin, command, role string) (*Instance, pluginstore.Tool, error) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if w := h.workers[plugin]; w != nil {
		if s := w.current.Load(); s != nil && s.ctx.Err() == nil {
			for _, tool := range s.plugin.Manifest.Tools {
				if tool.Name == command && slices.Contains(tool.Roles, role) {
					return s, tool, nil
				}
			}
			return nil, pluginstore.Tool{}, protocol.Errorf(protocol.CodeForbidden, "tool is unavailable to this role")
		}
	}
	return nil, pluginstore.Tool{}, protocol.Errorf(protocol.CodeEnvOffline, "hub plugin is offline")
}

func (s *Instance) Done() <-chan struct{} { return s.ctx.Done() }

func (s *Instance) Invoke(ctx context.Context, input *pb.HubPluginInvoke) (*pb.HubPluginToolResult, error) {
	if s.ctx.Err() != nil {
		return nil, protocol.Errorf(protocol.CodeEnvOffline, "hub plugin is offline")
	}
	select {
	case s.invocations <- struct{}{}:
		defer func() { <-s.invocations }()
	default:
		return nil, protocol.Errorf(protocol.CodeRateLimited, "hub plugin tool is busy")
	}
	ctx, cancel := context.WithTimeout(ctx, s.host.timing.call)
	defer cancel()
	reply, err := s.conn.Call(ctx, &pb.Envelope{Body: &pb.Envelope_HubPluginInvoke{HubPluginInvoke: input}})
	if err != nil {
		out := protocol.Errorf(protocol.CodeRefused, "hub plugin did not return a tool result")
		if ctx.Err() != nil || protocol.CodeOf(err) == protocol.CodeDisconnected {
			out.Msg.InFlight = true
		}
		return nil, out
	}
	if result := reply.GetHubPluginToolResult(); result != nil && len(result.GetOutput()) <= maxToolOutput {
		return &pb.HubPluginToolResult{Output: result.GetOutput()}, nil
	}
	bad := protocol.Errorf(protocol.CodeInvalid, "invalid hub plugin tool result")
	bad.Msg.InFlight = true
	return nil, bad
}
