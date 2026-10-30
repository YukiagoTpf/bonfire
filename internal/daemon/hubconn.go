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
// requests to the environment.
type HubLink struct {
	creds   *Credentials
	env     *Env
	ix      *Interactions
	dialogs *ScreenDialogs
	actions *Actions
	terms   *Terminals
	log     *slog.Logger
	// For tests: replaces the dialer's HTTP client.
	httpClient *http.Client
}

// NewHubLink creates the hub connection manager.
func NewHubLink(creds *Credentials, env *Env, ix *Interactions, dialogs *ScreenDialogs, actions *Actions, terms *Terminals, log *slog.Logger) *HubLink {
	if log == nil {
		log = slog.Default()
	}
	return &HubLink{creds: creds, env: env, ix: ix, dialogs: dialogs, actions: actions, terms: terms, log: log}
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
	if err := h.env.Attach(ctx, up, welcome.GetCursors()); err != nil {
		return err
	}
	h.ix.SetUplink(ctx, up)
	h.dialogs.SetUplink(ctx, up)
	if h.terms != nil {
		h.terms.SetUplink(up)
	}
	defer func() {
		if h.terms != nil {
			h.terms.SetUplink(nil)
		}
		dctx := context.WithoutCancel(ctx)
		h.dialogs.SetUplink(dctx, nil)
		h.ix.SetUplink(dctx, nil)
		h.env.Detach(dctx)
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
	info := h.env.Info()
	info.Launchers = h.actions.ListLaunchers().GetLaunchers()
	hello := &pb.DaemonHello{
		ProtocolVersion: protocol.Version,
		DaemonVersion:   version.Version,
		Hostname:        host,
		Envs:            []*pb.EnvInfo{info},
	}
	if h.terms != nil {
		hello.Capabilities = append(hello.Capabilities, protocol.CapTerminal)
	}
	return hello
}

// HandleRequest routes the hub's requests (docs/protocol.md §11).
func (h *HubLink) HandleRequest(ctx context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	switch b := req.Body.(type) {
	case *pb.Envelope_StartSession:
		s, err := h.actions.StartSession(ctx, b.StartSession)
		return wrap(&pb.Envelope{Body: &pb.Envelope_SessionSummary{SessionSummary: s}}, err)
	case *pb.Envelope_SendMessage:
		r, err := h.actions.SendMessage(ctx, b.SendMessage)
		return wrap(&pb.Envelope{Body: &pb.Envelope_SendResult{SendResult: r}}, err)
	case *pb.Envelope_SendKeys:
		return nil, h.actions.SendKeys(ctx, b.SendKeys)
	case *pb.Envelope_Interrupt:
		return nil, h.actions.Interrupt(ctx, b.Interrupt)
	case *pb.Envelope_ResolveInteraction:
		r := b.ResolveInteraction
		if h.ix.Pending(r.GetInteractionId()) {
			return nil, h.ix.Resolve(ctx, r.GetInteractionId(), r.GetResolution())
		}
		if handled, err := h.dialogs.Resolve(ctx, r.GetInteractionId(), r.GetResolution()); handled {
			return nil, err
		}
		return nil, protocol.Errorf(protocol.CodeExpired, "interaction %s is gone", r.GetInteractionId())
	case *pb.Envelope_ReadScreen:
		s, err := h.actions.ReadScreen(ctx, b.ReadScreen)
		return wrap(&pb.Envelope{Body: &pb.Envelope_Screen{Screen: s}}, err)
	case *pb.Envelope_ListLaunchers:
		return &pb.Envelope{Body: &pb.Envelope_LauncherList{LauncherList: h.actions.ListLaunchers()}}, nil
	case *pb.Envelope_SourceItemsRequest:
		p, err := h.actions.SourceItems(b.SourceItemsRequest)
		return wrap(&pb.Envelope{Body: &pb.Envelope_SourceItemsPage{SourceItemsPage: p}}, err)
	case *pb.Envelope_SourceItemFull:
		it, err := h.actions.SourceItemFull(b.SourceItemFull)
		return wrap(&pb.Envelope{Body: &pb.Envelope_Item{Item: it}}, err)
	case *pb.Envelope_TerminalOpen:
		if h.terms == nil {
			return nil, protocol.Errorf(protocol.CodeUnsupported, "no terminal streams")
		}
		st, err := h.terms.Open(ctx, b.TerminalOpen)
		return wrap(&pb.Envelope{Body: &pb.Envelope_TerminalState{TerminalState: st}}, err)
	}
	return nil, protocol.Errorf(protocol.CodeUnsupported, "unsupported request")
}

// wrap returns the reply, or only the error if there is one.
func wrap(env *pb.Envelope, err error) (*pb.Envelope, error) {
	if err != nil {
		return nil, err
	}
	return env, nil
}

// HandleEvent applies the hub's events.
func (h *HubLink) HandleEvent(ctx context.Context, ev *pb.Envelope) {
	if ack := ev.GetItemsAck(); ack != nil {
		h.env.HandleItemsAck(ctx, ack)
		return
	}
	if h.terms == nil {
		return
	}
	switch b := ev.Body.(type) {
	case *pb.Envelope_TerminalInput:
		h.terms.Input(b.TerminalInput)
	case *pb.Envelope_TerminalResize:
		h.terms.Resize(b.TerminalResize)
	case *pb.Envelope_TerminalScroll:
		h.terms.Scroll(b.TerminalScroll)
	case *pb.Envelope_TerminalClose:
		h.terms.Close(b.TerminalClose.GetSession().GetSessionId())
	case *pb.Envelope_TerminalKeepalive:
		h.terms.Keepalive(b.TerminalKeepalive.GetSessions())
	}
}

type connUplink struct{ conn *protocol.Conn }

func (u *connUplink) Notify(ctx context.Context, ev *pb.Envelope) error {
	ctx, cancel := context.WithTimeout(ctx, notifyTimeout)
	defer cancel()
	return u.conn.Notify(ctx, ev)
}
