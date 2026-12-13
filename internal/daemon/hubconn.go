package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/YukiagoTpf/bonfire/internal/certpin"
	"github.com/YukiagoTpf/bonfire/internal/daemon/effects"
	"github.com/YukiagoTpf/bonfire/internal/pluginmanage"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/repogit"
	"github.com/YukiagoTpf/bonfire/internal/version"
)

// Reconnect timing (docs/protocol.md §3.2).
const (
	backoffMin    = time.Second
	backoffMax    = 30 * time.Second
	stableAfter   = 10 * time.Second
	notifyTimeout = 10 * time.Second
	callTimeout   = 15 * time.Second
)

// Environment is one in-process environment served by a daemon (such as the
// legacy herdr stack or a headless runtime environment). Multiple in-process
// environments can coexist on one HubLink alongside remote environments (WSL,
// plugins).
type Environment interface {
	ID() string
	Info() *pb.EnvInfo
	Capabilities() []string
	Attach(ctx context.Context, up Uplink, cursors []*pb.ItemCursor) error
	Detach(ctx context.Context)
	HandleRequest(ctx context.Context, req *pb.Envelope) (*pb.Envelope, error)
	HandleEvent(ctx context.Context, ev *pb.Envelope)
}

// interactionOwner is optionally implemented by an Environment so HubLink can
// route ResolveInteraction (which carries only interaction_id, not env_id)
// across coexisting in-process environments.
type interactionOwner interface {
	OwnsInteraction(id string) bool
}

// HubLink keeps the machine connected to its hub and routes the hub's
// requests to the environments: the in-process ones (native + extra) and any
// served by other processes (WSL, plugins).
type HubLink struct {
	effects      *effects.Journal
	creds        *Credentials
	mu           sync.RWMutex
	started      bool
	pairingConn  *protocol.Conn // guarded by mu
	pairRequests bool           // guarded by mu
	native       Environment
	extra        []Environment
	remotes      *Remotes
	ledger       *repogit.Tracker
	plugins      *pluginmanage.Manager
	log          *slog.Logger
	// update answers UpdateDaemon; nil when this daemon does not update
	// itself, and then it does not say it can.
	update func(context.Context) (*pb.UpdateStarted, error)
	// For tests: replaces the dialer's HTTP client.
	httpClient *http.Client
}

// NewHubLink creates the hub connection manager for one herdr environment.
func NewHubLink(creds *Credentials, env *Env, ix *Interactions, dialogs *ScreenDialogs, actions *Actions, terms *Terminals, log *slog.Logger) *HubLink {
	return newHubLink(creds, &stack{env: env, ix: ix, dialogs: dialogs, actions: actions, terms: terms, live: NewLiveTails(env, log)}, log)
}

// NewHubLinkWithEnvs creates a hub connection manager serving one or more
// in-process environments (the first becomes the default fallback when a
// request omits env_id).
func NewHubLinkWithEnvs(creds *Credentials, log *slog.Logger, envs ...Environment) *HubLink {
	var primary Environment
	var extra []Environment
	for _, e := range envs {
		if e == nil {
			continue
		}
		if primary == nil {
			primary = e
		} else {
			extra = append(extra, e)
		}
	}
	h := newHubLink(creds, primary, log)
	h.extra = extra
	return h
}

func newHubLink(creds *Credentials, native Environment, log *slog.Logger) *HubLink {
	if log == nil {
		log = slog.Default()
	}
	h := &HubLink{creds: creds, native: native, log: log}
	if st, ok := native.(*stack); ok && st.actions != nil {
		h.effects = effects.New(st.actions.stateDir, "effects")
	}
	if creds != nil && creds.Pin != "" {
		h.httpClient = certpin.Client(creds.Pin)
	}
	return h
}

// AddEnv registers an additional in-process environment on this HubLink.
// It must be called before Run; calling it after Run starts returns an error.
func (h *HubLink) AddEnv(e Environment) error {
	if e == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.started {
		return errors.New("daemon: AddEnv called after HubLink.Run started")
	}
	if h.native == nil {
		h.native = e
		return nil
	}
	h.extra = append(h.extra, e)
	return nil
}

func (h *HubLink) localEnvs() []Environment {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]Environment, 0, 1+len(h.extra))
	if h.native != nil {
		out = append(out, h.native)
	}
	for _, e := range h.extra {
		if e != nil {
			out = append(out, e)
		}
	}
	return out
}

// errFatal ends reconnecting: the hub rejected this machine for good.
var errFatal = errors.New("hub rejected this machine")

// Run connects and reconnects until ctx ends or the hub rejects us.
func (h *HubLink) Run(ctx context.Context) error {
	h.mu.Lock()
	h.started = true
	h.mu.Unlock()
	delay := backoffMin
	for {
		start := time.Now()
		err := h.session(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, errFatal) {
			h.log.Error("hub rejected this machine; not reconnecting", "err", err)
			return err
		}
		if time.Since(start) > stableAfter {
			delay = backoffMin
		}
		wait := time.Duration(float64(delay) * (0.7 + 0.3*rand.Float64()))
		h.log.Info("hub connection lost", "err", err, "retry_in", wait.Round(time.Millisecond))
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
		delay = min(delay*2, backoffMax)
		if websocket.CloseStatus(err) == protocol.CloseOverloaded {
			delay = max(delay, 5*time.Second)
		}
	}
}

func (h *HubLink) dialURL() string {
	u := strings.TrimRight(h.creds.HubURL, "/")
	u = strings.Replace(u, "https://", "wss://", 1)
	u = strings.Replace(u, "http://", "ws://", 1)
	return u + "/v1/daemon"
}

// session runs one connection from dial to disconnect.
func (h *HubLink) session(ctx context.Context) error {
	dctx, cancel := context.WithTimeout(ctx, callTimeout)
	ws, _, err := websocket.Dial(dctx, h.dialURL(), &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bonfire " + h.creds.Token}},
		HTTPClient: h.httpClient,
	})
	cancel()
	if err != nil {
		return fmt.Errorf("dial: %w", err)
	}
	conn := protocol.NewConn(protocol.NewWebSocket(ws), h, h.log)
	runErr := make(chan error, 1)
	go func() { runErr <- conn.Run(ctx) }()
	defer conn.Close("bye")

	hctx, cancel := context.WithTimeout(ctx, callTimeout)
	reply, err := conn.Call(hctx, &pb.Envelope{Body: &pb.Envelope_DaemonHello{DaemonHello: h.hello()}})
	cancel()
	if err != nil {
		return h.classify(err, runErr)
	}
	welcome := reply.GetDaemonWelcome()
	if welcome == nil {
		return fmt.Errorf("handshake: unexpected reply")
	}
	h.log.Info("connected to hub", "hub", welcome.GetHubId(), "machine", welcome.GetMachineId())
	h.mu.Lock()
	h.pairingConn = conn
	h.pairRequests = protocol.HasCap(welcome.GetCapabilities(), protocol.CapPairRequests)
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		h.pairingConn, h.pairRequests = nil, false
		h.mu.Unlock()
	}()

	cursors := welcome.GetCursors()
	locals := h.localEnvs()
	up := newLedgerUplink(conn, welcome, h.ledger)
	if h.plugins != nil && protocol.HasCap(welcome.GetCapabilities(), protocol.CapPlugins) {
		defer h.plugins.Publish(ctx, conn)()
	}
	for _, env := range locals {
		up.local[env.ID()] = true
	}
	defer up.runLedger(ctx)()
	attached := make([]Environment, 0, len(locals))
	for i, env := range locals {
		if err := env.Attach(ctx, up, cursorsForEnv(cursors, env, i == 0)); err != nil {
			dctx := context.WithoutCancel(ctx)
			for j := len(attached) - 1; j >= 0; j-- {
				attached[j].Detach(dctx)
			}
			return err
		}
		attached = append(attached, env)
	}
	h.remotes.attach(ctx, up, cursors)
	defer func() {
		dctx := context.WithoutCancel(ctx)
		h.remotes.detach(dctx)
		for i := len(attached) - 1; i >= 0; i-- {
			attached[i].Detach(dctx)
		}
	}()

	select {
	case err := <-runErr:
		return h.classify(err, nil)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func cursorsForEnv(all []*pb.ItemCursor, env Environment, isPrimary bool) []*pb.ItemCursor {
	if len(all) == 0 {
		return nil
	}
	id := env.ID()
	var out []*pb.ItemCursor
	for _, c := range all {
		cid := c.GetEnvId()
		if cid == id || (cid == "" && isPrimary) {
			out = append(out, c)
		}
	}
	return out
}

// classify turns close codes that mean "do not come back" into errFatal.
func (h *HubLink) classify(err error, runErr chan error) error {
	if runErr != nil {
		select {
		case e := <-runErr:
			if e != nil {
				err = e
			}
		case <-time.After(100 * time.Millisecond):
		}
	}
	switch websocket.CloseStatus(err) {
	case protocol.CloseAuth, protocol.CloseRevoked, protocol.CloseVersion:
		return fmt.Errorf("%w: %v", errFatal, err)
	case protocol.CloseReplaced:
		// Only a live connection hears this: another daemon with the same
		// credentials took over. Retrying would make the two fight.
		return fmt.Errorf("%w: another bonfire daemon with these credentials connected: %v", errFatal, err)
	}
	return err
}

func (h *HubLink) hello() *pb.DaemonHello {
	host, _ := os.Hostname()
	locals := h.localEnvs()
	envs := make([]*pb.EnvInfo, 0, len(locals))
	var caps []string
	addCap := func(c string) {
		if c != "" && !slices.Contains(caps, c) {
			caps = append(caps, c)
		}
	}
	for _, env := range locals {
		if info := env.Info(); info != nil {
			envs = append(envs, info)
		}
		for _, c := range env.Capabilities() {
			addCap(c)
		}
	}
	if h.update != nil {
		addCap(protocol.CapUpdate)
	}
	if h.plugins != nil {
		addCap(protocol.CapPlugins)
	}
	addCap(protocol.CapHubPlugins)
	if h.effects != nil {
		addCap(protocol.CapEffectIDs)
	}
	envs = append(envs, h.remotes.infos()...)
	return &pb.DaemonHello{
		ProtocolVersion: protocol.Version,
		DaemonVersion:   version.Version,
		DaemonBuild:     version.BuildNumber(),
		Hostname:        host,
		Capabilities:    caps,
		Envs:            envs,
	}
}

// HandleRequest routes the hub's requests by environment
// (docs/protocol.md §11).
func (h *HubLink) HandleRequest(ctx context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	id := req.GetStartSession().GetEffectId()
	if id == "" {
		id = req.GetSendMessage().GetEffectId()
	}
	if id == "" {
		return h.dispatchRequest(ctx, req)
	}
	if h.effects == nil {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "daemon receipts unavailable")
	}
	return h.effects.Do(ctx, id, false, func() (*pb.Envelope, error) { return h.dispatchRequest(ctx, req) })
}

func (h *HubLink) dispatchRequest(ctx context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	if r := req.GetPluginMachineRequest(); r != nil {
		if h.plugins == nil || r.GetRequest().GetHub() {
			return nil, protocol.Errorf(protocol.CodeUnsupported, "machine plugin management is unavailable")
		}
		return h.plugins.Handle(ctx, r.GetRequesterId(), r.GetRequest())
	}
	if req.GetUpdateDaemon() != nil {
		// The machine's, not an environment's.
		if h.update == nil {
			return nil, protocol.Errorf(protocol.CodeUnsupported, "this daemon does not update itself")
		}
		r, err := h.update(ctx)
		if err != nil {
			return nil, err
		}
		return &pb.Envelope{Body: &pb.Envelope_UpdateStarted{UpdateStarted: r}}, nil
	}
	if req.GetInputIdleRequest() != nil {
		// The machine's too: a WSL environment's is its Windows host's.
		return inputIdleReply(ctx), nil
	}
	if r := h.remoteFor(req); r != nil {
		return r.call(ctx, req)
	}
	env := h.localFor(req)
	if env == nil || folderRequest(req) && envOf(req) != env.ID() {
		return nil, protocol.Errorf(protocol.CodeEnvOffline, "environment %q is not registered", envOf(req))
	}
	reply, err := env.HandleRequest(ctx, req)
	if checked := reply.GetFolderCheck(); checked != nil && checked.RepoRoot != "" {
		// The hub can call as soon as it sees the hello, before
		// the environment has attached its reporting uplink.
		if checked.RepoKey == "" && h.creds != nil {
			checked.RepoKey = (repogit.Repo{Root: checked.RepoRoot}).Key(h.creds.MachineID)
		}
		h.ledger.WatchCheckout(env.ID(), checked.RepoRoot, checked.RepoKey)
	}
	return reply, err
}

func folderRequest(req *pb.Envelope) bool {
	return req.GetBrowseFolders() != nil || req.GetCheckFolder() != nil
}

// HandleEvent routes the hub's events by environment.
func (h *HubLink) HandleEvent(ctx context.Context, ev *pb.Envelope) {
	if ka := ev.GetTerminalKeepalive(); ka != nil && (h.remotes != nil || len(h.localEnvs()) > 1) {
		// One keepalive lists streams of every environment.
		byEnv := map[string][]*pb.SessionRef{}
		for _, ref := range ka.GetSessions() {
			byEnv[ref.GetEnvId()] = append(byEnv[ref.GetEnvId()], ref)
		}
		for envID, refs := range byEnv {
			part := &pb.Envelope{Body: &pb.Envelope_TerminalKeepalive{TerminalKeepalive: &pb.TerminalKeepalive{Sessions: refs}}}
			if r := h.remotes.route(envID); r != nil {
				r.notify(ctx, part)
			} else if env := h.localByID(envID); env != nil {
				env.HandleEvent(ctx, part)
			}
		}
		return
	}
	if r := h.remoteFor(ev); r != nil {
		r.notify(ctx, ev)
		return
	}
	if env := h.localFor(ev); env != nil {
		env.HandleEvent(ctx, ev)
	}
}

// remoteFor is the remote environment a message is for, or nil.
func (h *HubLink) remoteFor(env *pb.Envelope) *remoteEnv {
	if h.remotes == nil {
		return nil
	}
	if r := env.GetResolveInteraction(); r != nil {
		return h.remotes.owner(r.GetInteractionId())
	}
	return h.remotes.route(envOf(env))
}

func (h *HubLink) localFor(env *pb.Envelope) Environment {
	locals := h.localEnvs()
	if len(locals) == 0 {
		return nil
	}
	if r := env.GetResolveInteraction(); r != nil {
		id := r.GetInteractionId()
		for _, e := range locals {
			if owner, ok := e.(interactionOwner); ok && owner.OwnsInteraction(id) {
				return e
			}
		}
		return locals[0]
	}
	return h.localByID(envOf(env))
}

func (h *HubLink) localByID(envID string) Environment {
	locals := h.localEnvs()
	if len(locals) == 0 {
		return nil
	}
	if envID == "" {
		return locals[0]
	}
	for _, e := range locals {
		if e.ID() == envID {
			return e
		}
	}
	// Preserve legacy single-environment fallback when no extra local env is registered.
	if len(locals) == 1 {
		return locals[0]
	}
	return nil
}

// envOf is the environment a message names: its env_id, or its session's.
func envOf(env *pb.Envelope) string {
	m := env.ProtoReflect()
	od := m.Descriptor().Oneofs().ByName("body")
	if od == nil {
		return ""
	}
	fd := m.WhichOneof(od)
	if fd == nil || fd.Message() == nil {
		return ""
	}
	body := m.Get(fd).Message()
	fields := body.Descriptor().Fields()
	if f := fields.ByName("env_id"); f != nil && f.Kind() == protoreflect.StringKind {
		if id := body.Get(f).String(); id != "" {
			return id
		}
	}
	if f := fields.ByName("session"); f != nil && f.Message() != nil && !f.IsList() {
		if ref, ok := body.Get(f).Message().Interface().(*pb.SessionRef); ok {
			return ref.GetEnvId()
		}
	}
	return ""
}
