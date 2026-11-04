package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/coder/websocket"

	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/YukiagoTpf/bonfire/internal/certpin"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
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

// HubLink keeps the machine connected to its hub and routes the hub's
// requests to the environments: the one in this process and any served by
// other processes (WSL, plugins).
type HubLink struct {
	creds   *Credentials
	native  *stack
	remotes *Remotes
	log     *slog.Logger
	// update answers UpdateDaemon; nil when this daemon does not update
	// itself, and then it does not say it can.
	update func(context.Context) (*pb.UpdateStarted, error)
	// For tests: replaces the dialer's HTTP client.
	httpClient *http.Client
}

// NewHubLink creates the hub connection manager for one environment.
func NewHubLink(creds *Credentials, env *Env, ix *Interactions, dialogs *ScreenDialogs, actions *Actions, terms *Terminals, log *slog.Logger) *HubLink {
	return newHubLink(creds, &stack{env: env, ix: ix, dialogs: dialogs, actions: actions, terms: terms, live: NewLiveTails(env, log)}, log)
}

func newHubLink(creds *Credentials, native *stack, log *slog.Logger) *HubLink {
	if log == nil {
		log = slog.Default()
	}
	h := &HubLink{creds: creds, native: native, log: log}
	if creds.Pin != "" {
		h.httpClient = certpin.Client(creds.Pin)
	}
	return h
}

// errFatal ends reconnecting: the hub rejected this machine for good.
var errFatal = errors.New("hub rejected this machine")

// Run connects and reconnects until ctx ends or the hub rejects us.
func (h *HubLink) Run(ctx context.Context) error {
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

	up := &connUplink{conn: conn}
	cursors := welcome.GetCursors()
	if err := h.native.attach(ctx, up, cursors); err != nil {
		return err
	}
	h.remotes.attach(ctx, up, cursors)
	defer func() {
		dctx := context.WithoutCancel(ctx)
		h.remotes.detach(dctx)
		h.native.detach(dctx)
	}()

	select {
	case err := <-runErr:
		return h.classify(err, nil)
	case <-ctx.Done():
		return ctx.Err()
	}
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
	hello := &pb.DaemonHello{
		ProtocolVersion: protocol.Version,
		DaemonVersion:   version.Version,
		DaemonBuild:     version.BuildNumber(),
		Hostname:        host,
		Envs:            append([]*pb.EnvInfo{h.native.info()}, h.remotes.infos()...),
	}
	if h.native.terms != nil {
		hello.Capabilities = append(hello.Capabilities, protocol.CapTerminal)
	}
	if h.update != nil {
		hello.Capabilities = append(hello.Capabilities, protocol.CapUpdate)
	}
	if h.native.tunnels != nil {
		hello.Capabilities = append(hello.Capabilities, protocol.CapTunnel)
	}
	return hello
}

// HandleRequest routes the hub's requests by environment
// (docs/protocol.md §11).
func (h *HubLink) HandleRequest(ctx context.Context, req *pb.Envelope) (*pb.Envelope, error) {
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
	return h.native.HandleRequest(ctx, req)
}

// HandleEvent routes the hub's events by environment.
func (h *HubLink) HandleEvent(ctx context.Context, ev *pb.Envelope) {
	if ka := ev.GetTerminalKeepalive(); ka != nil && h.remotes != nil {
		// One keepalive lists streams of every environment.
		byEnv := map[string][]*pb.SessionRef{}
		for _, ref := range ka.GetSessions() {
			byEnv[ref.GetEnvId()] = append(byEnv[ref.GetEnvId()], ref)
		}
		for envID, refs := range byEnv {
			part := &pb.Envelope{Body: &pb.Envelope_TerminalKeepalive{TerminalKeepalive: &pb.TerminalKeepalive{Sessions: refs}}}
			if r := h.remotes.route(envID); r != nil {
				r.notify(ctx, part)
			} else {
				h.native.HandleEvent(ctx, part)
			}
		}
		return
	}
	if r := h.remoteFor(ev); r != nil {
		r.notify(ctx, ev)
		return
	}
	h.native.HandleEvent(ctx, ev)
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

type connUplink struct{ conn *protocol.Conn }

func (u *connUplink) Notify(ctx context.Context, ev *pb.Envelope) error {
	ctx, cancel := context.WithTimeout(ctx, notifyTimeout)
	defer cancel()
	return u.conn.Notify(ctx, ev)
}
