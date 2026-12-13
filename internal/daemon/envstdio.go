package daemon

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/repogit"
	"github.com/YukiagoTpf/bonfire/internal/version"
)

// An environment daemon with nothing to follow exits, so its WSL
// distribution can stop (docs/architecture.md §12.2).
var (
	idleCheckEvery = 30 * time.Second
	idleExitAfter  = 10 * time.Minute
)

// RuntimeEnvIDFor is the id of the runtime environment beside an
// environment: the configured one for the machine's own daemon, and one
// derived from the environment's id for an environment daemon, whose
// runtime shares the machine with its parent's.
func RuntimeEnvIDFor(env string, cfg *Config) string {
	id := cfg.Runtime.EffectiveEnvID()
	if env == "native" {
		return id
	}
	return env + ":" + id
}

// RunEnv serves one environment to a parent daemon over r and w
// (docs/protocol.md §11.4): `bonfire env --stdio` inside WSL. It has no
// hub connection or token of its own. It ends when the parent goes away,
// or once herdr has been down with no session for idleExitAfter.
//
// With [runtime] on it also serves the headless runtime environment
// beside its herdr one: the two share the distribution's filesystem
// (docs/ledger.md §2.1.1).
func RunEnv(ctx context.Context, id string, r io.Reader, w io.Writer, log *slog.Logger) error {
	if log == nil {
		log = slog.Default()
	}
	home, err := Home()
	if err != nil {
		return err
	}
	cfg, err := LoadConfig(ConfigPath(home))
	if err != nil {
		return err
	}
	st, err := buildStack(id, home, cfg, log)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Built before st.run so the local socket knows runtime session
	// tokens; started in the background so a slow recovery never holds up
	// herdr or the parent.
	var rtEnv *runtimeenv.Env
	if cfg.Runtime.IsEnabled() {
		candidate, rerr := buildRuntimeEnv(home, cfg, RuntimeEnvIDFor(id, cfg), id, st.files, DefaultRuntimeAdapters(), DefaultHolderManager(home), st.actions.team, log)
		if rerr != nil {
			log.Error("headless runtime env init failed; continuing with herdr only", "err", rerr)
		} else {
			rtEnv = candidate
			st.actions.SetRuntimeCaller(rtEnv.ResolveCaller)
			defer func() {
				sctx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer scancel()
				rtEnv.Shutdown(sctx)
			}()
		}
	}
	// Following a running distribution must still let it go idle.
	st.run(ctx)
	if rtEnv != nil {
		go func(env *runtimeenv.Env) {
			if serr := env.Start(ctx); serr != nil {
				log.Error("headless runtime env start failed; continuing with herdr only", "err", serr)
			}
		}(rtEnv)
	}
	if rtEnv == nil {
		return serveParent(ctx, st, nil, r, w, log)
	}
	return serveParent(ctx, st, rtEnv, r, w, log)
}

// envMux serves an environment daemon's environments to its parent: its
// herdr one, and the headless runtime beside it (nil when [runtime] is
// off). Messages name their environment; a card is answered where it was
// opened.
type envMux struct {
	primary, extra Environment
	ledger         *repogit.Tracker
}

func (m *envMux) HandleRequest(ctx context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	env := m.pick(req)
	reply, err := env.HandleRequest(ctx, req)
	// A folder checked in either environment is watched for commits.
	if checked := reply.GetFolderCheck(); checked != nil && m.ledger != nil {
		m.ledger.WatchCheckout(env.ID(), checked.RepoRoot, checked.RepoKey)
	}
	return reply, err
}

func (m *envMux) HandleEvent(ctx context.Context, ev *pb.Envelope) {
	if ev.GetTerminalKeepalive() != nil {
		// One keepalive lists the streams of both.
		m.primary.HandleEvent(ctx, ev)
		if m.extra != nil {
			m.extra.HandleEvent(ctx, ev)
		}
		return
	}
	m.pick(ev).HandleEvent(ctx, ev)
}

func (m *envMux) pick(env *pb.Envelope) Environment {
	if m.extra == nil {
		return m.primary
	}
	if u := env.GetEnvUpdate(); u != nil {
		if u.GetEnv().GetEnvId() == m.extra.ID() {
			return m.extra
		}
		return m.primary
	}
	if r := env.GetResolveInteraction(); r != nil {
		if owner, ok := m.extra.(interactionOwner); ok && owner.OwnsInteraction(r.GetInteractionId()) {
			return m.extra
		}
		return m.primary
	}
	if envOf(env) == m.extra.ID() {
		return m.extra
	}
	return m.primary
}

func cursorsOf(all []*pb.ItemCursor, env string) []*pb.ItemCursor {
	var out []*pb.ItemCursor
	for _, c := range all {
		if c.GetEnvId() == env {
			out = append(out, c)
		}
	}
	return out
}

// idleReporter is an environment that can say whether it has nothing
// open: no session at work, waiting or held ready for the next message.
type idleReporter interface {
	Idle() bool
}

// envDaemonBusy reports whether an environment daemon has something to
// stay up for: herdr or a terminal session, or a headless session that
// is not closed or released.
func envDaemonBusy(st *stack, rt Environment) bool {
	if !st.env.Idle() {
		return true
	}
	if r, ok := rt.(idleReporter); ok {
		return !r.Idle()
	}
	return false
}

func serveParent(ctx context.Context, st *stack, rt Environment, r io.Reader, w io.Writer, log *slog.Logger) error {
	if log == nil {
		log = slog.Default()
	}
	conn := protocol.NewConn(protocol.NewStream(r, w, nil), &envMux{primary: st, extra: rt, ledger: st.ledger}, log)
	runErr := make(chan error, 1)
	go func() { runErr <- conn.Run(ctx) }()
	defer conn.Close("bye")

	hello := &pb.DaemonHello{
		ProtocolVersion: protocol.Version, DaemonVersion: version.Version,
		Envs: []*pb.EnvInfo{st.Info()}, Capabilities: []string{protocol.CapAddProject, protocol.CapStall},
	}
	if st.ledger != nil {
		hello.Capabilities = append(hello.Capabilities, protocol.CapLedger, protocol.CapLedgerSync)
	}
	if st.terms != nil {
		hello.Capabilities = append(hello.Capabilities, protocol.CapTerminal)
	}
	if rt != nil {
		hello.Envs = append(hello.Envs, rt.Info())
		for _, c := range rt.Capabilities() {
			if !slices.Contains(hello.Capabilities, c) {
				hello.Capabilities = append(hello.Capabilities, c)
			}
		}
	}
	hctx, cancel := context.WithTimeout(ctx, callTimeout)
	reply, err := conn.Call(hctx, &pb.Envelope{Body: &pb.Envelope_DaemonHello{DaemonHello: hello}})
	cancel()
	if err != nil {
		return fmt.Errorf("hello: %w", err)
	}
	welcome := reply.GetDaemonWelcome()
	up := newLedgerUplink(conn, welcome, st.ledger)
	up.local[st.ID()] = true
	if rt != nil {
		up.local[rt.ID()] = true
	}
	defer up.runLedger(ctx)()
	if err := st.Attach(ctx, up, cursorsOf(welcome.GetCursors(), st.ID())); err != nil {
		return err
	}
	defer st.Detach(context.WithoutCancel(ctx))
	if rt != nil {
		if err := rt.Attach(ctx, up, cursorsOf(welcome.GetCursors(), rt.ID())); err != nil {
			return err
		}
		defer rt.Detach(context.WithoutCancel(ctx))
	}

	t := time.NewTicker(idleCheckEvery)
	defer t.Stop()
	var idleSince time.Time
	for {
		select {
		case <-runErr:
			return nil // the parent went away
		case <-ctx.Done():
			return nil
		case now := <-t.C:
			busy := envDaemonBusy(st, rt)
			switch {
			case busy:
				idleSince = time.Time{}
			case idleSince.IsZero():
				idleSince = now
			case now.Sub(idleSince) >= idleExitAfter:
				log.Info("herdr is gone and nothing runs; exiting so WSL can sleep")
				return nil
			}
		}
	}
}
