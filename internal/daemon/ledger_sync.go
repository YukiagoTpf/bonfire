package daemon

import (
	"context"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/repogit"
)

type connUplink struct {
	conn         *protocol.Conn
	ledger       *repogit.Tracker
	local        map[string]bool
	machine      string
	syncLedger   bool
	hubPlugins   bool
	restoreDraft bool
}

func newLedgerUplink(conn *protocol.Conn, welcome *pb.DaemonWelcome, tracker *repogit.Tracker) *connUplink {
	u := &connUplink{conn: conn, local: map[string]bool{}, machine: welcome.GetMachineId(),
		hubPlugins:   protocol.HasCap(welcome.GetCapabilities(), protocol.CapHubPlugins),
		restoreDraft: protocol.HasCap(welcome.GetCapabilities(), protocol.CapRestoreDraft)}
	if u.machine != "" && protocol.HasCap(welcome.GetCapabilities(), protocol.CapLedger) {
		u.ledger = tracker
		u.syncLedger = protocol.HasCap(welcome.GetCapabilities(), protocol.CapLedgerSync)
	}
	return u
}

func (u *connUplink) MachineID() string { return u.machine }

func (u *connUplink) Notify(ctx context.Context, ev *pb.Envelope) error {
	ctx, cancel := context.WithTimeout(ctx, notifyTimeout)
	defer cancel()
	report := ev.GetSessionsReport()
	localLedger := report != nil && u.ledger != nil && u.local[report.EnvId]
	if localLedger {
		u.ledger.Enrich(ctx, u.machine, report)
	}
	err := u.conn.Notify(ctx, ev)
	if err == nil && localLedger && u.syncLedger {
		u.ledger.Observe(report)
	}
	return err
}

func (u *connUplink) runLedger(ctx context.Context) func() {
	if u.ledger == nil || !u.syncLedger {
		return func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		u.ledger.Run(ctx, func(env string) bool { return u.local[env] }, func(ctx context.Context, r *pb.ReportGitCommits) error {
			_, err := u.Call(ctx, &pb.Envelope{Body: &pb.Envelope_ReportGitCommits{ReportGitCommits: r}})
			return err
		})
	}()
	return func() {
		cancel()
		<-done
	}
}

func (u *connUplink) ProjectContext(ctx context.Context, env, cwd string, delta bool, since string) (*pb.ProjectContextReply, error) {
	if u.ledger == nil || !u.syncLedger || !u.local[env] || cwd == "" {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	repo, _ := u.ledger.Cache.Lookup(ctx, cwd)
	reply, err := u.Call(ctx, &pb.Envelope{Body: &pb.Envelope_ProjectContextRequest{ProjectContextRequest: &pb.ProjectContextRequest{
		EnvId: env, Dir: cwd, RepoKey: repo.Key(u.machine), Delta: delta, SinceId: since,
	}}})
	return reply.GetProjectContextReply(), err
}
