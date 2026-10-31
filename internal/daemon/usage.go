package daemon

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const usageEvery = time.Minute

// Usage reports the accounts behind the agents (a gateway's) and which
// account each open session is on, once a minute while connected
// (docs/protocol.md §5.1).
type Usage struct {
	env      *Env
	live     *LiveTails
	adapters []agent.Adapter
	log      *slog.Logger

	mu     sync.Mutex
	uplink Uplink
}

func NewUsage(env *Env, live *LiveTails, adapters []agent.Adapter, log *slog.Logger) *Usage {
	if log == nil {
		log = slog.Default()
	}
	return &Usage{env: env, live: live, adapters: adapters, log: log}
}

func (u *Usage) SetUplink(up Uplink) {
	u.mu.Lock()
	u.uplink = up
	u.mu.Unlock()
}

// Run reports until ctx ends, first a little after the start.
func (u *Usage) Run(ctx context.Context) {
	wait := 5 * time.Second
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = usageEvery
		u.report(ctx)
	}
}

func (u *Usage) report(ctx context.Context) {
	u.mu.Lock()
	up := u.uplink
	u.mu.Unlock()
	if up == nil {
		return
	}
	rep := &pb.UsageReport{EnvId: u.env.ID, SessionAccounts: map[string]string{}}
	open := u.live.watching()
	for _, ad := range u.adapters {
		acc, ok := ad.(agent.Accounts)
		if !ok {
			continue
		}
		var mine []string
		for _, sid := range open {
			if strings.HasPrefix(sid, ad.Kind()+":") {
				mine = append(mine, sid)
			}
		}
		usage, on, err := acc.Accounts(ctx, mine)
		if err != nil {
			u.log.Debug("reading accounts failed", "agent", ad.Kind(), "err", err)
			continue
		}
		if usage == nil {
			continue
		}
		rep.Usage = append(rep.Usage, usage)
		for sid, id := range on {
			rep.SessionAccounts[sid] = id
		}
	}
	if len(rep.Usage) > 0 {
		up.Notify(ctx, &pb.Envelope{Body: &pb.Envelope_UsageReport{UsageReport: rep}})
	}
}
