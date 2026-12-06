package daemon

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/version"
)

// An environment daemon with nothing to follow exits, so its WSL
// distribution can stop (docs/architecture.md §12.2).
var (
	idleCheckEvery = 30 * time.Second
	idleExitAfter  = 10 * time.Minute
)

// RunEnv serves one environment to a parent daemon over r and w
// (docs/protocol.md §11.4): `bonfire env --stdio` inside WSL. It has no
// hub connection or token of its own. It ends when the parent goes away,
// or once herdr has been down with no session for idleExitAfter.
func RunEnv(ctx context.Context, id string, r io.Reader, w io.Writer, log *slog.Logger) error {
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
	// Following a running distribution must still let it go idle.
	st.run(ctx)
	return serveParent(ctx, st, r, w, log)
}

func serveParent(ctx context.Context, st *stack, r io.Reader, w io.Writer, log *slog.Logger) error {
	conn := protocol.NewConn(protocol.NewStream(r, w, nil), st, log)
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
	hctx, cancel := context.WithTimeout(ctx, callTimeout)
	reply, err := conn.Call(hctx, &pb.Envelope{Body: &pb.Envelope_DaemonHello{DaemonHello: hello}})
	cancel()
	if err != nil {
		return fmt.Errorf("hello: %w", err)
	}
	welcome := reply.GetDaemonWelcome()
	up := newLedgerUplink(conn, welcome, st.ledger)
	up.local[st.ID()] = true
	defer up.runLedger(ctx)()
	if err := st.Attach(ctx, up, welcome.GetCursors()); err != nil {
		return err
	}
	defer st.Detach(context.WithoutCancel(ctx))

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
			switch {
			case !st.env.Idle():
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
