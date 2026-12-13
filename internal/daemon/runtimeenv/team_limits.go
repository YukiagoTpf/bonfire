package runtimeenv

import (
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// TeamLimits is the local daemon's [team] policy. CountSpawn charges the
// daily budget shared with the terminal environment.
type TeamLimits struct {
	Disabled            bool
	AllowWorkerSpawn    bool
	MaxWorkers          int
	MaxWorkersPerLeader int
	CountSpawn          func(time.Time) error
}

func (e *Env) reserveTeamStart(m *pb.StartSession, key string) (func(), error) {
	release := func() {}
	role := m.GetRole()
	if role < pb.SessionRole_SESSION_ROLE_KEEPER || role > pb.SessionRole_SESSION_ROLE_WORKER || e.team.CountSpawn == nil {
		return release, nil
	}
	if e.team.Disabled {
		return nil, protocol.Errorf(protocol.CodeForbidden, "agent teams are off on this machine ([team] disable)")
	}
	resumed := m.GetResumeAgentSessionId() != ""
	if role == pb.SessionRole_SESSION_ROLE_WORKER {
		parent, err := e.reserveWorker(key, m.GetParentPaneId(), resumed)
		if err != nil {
			return nil, err
		}
		m.ParentPaneId = parent
		if !resumed {
			release = func() {
				e.mu.Lock()
				defer e.mu.Unlock()
				delete(e.workerStarts, key)
			}
		}
	}
	if role != pb.SessionRole_SESSION_ROLE_KEEPER && !resumed {
		if err := e.team.CountSpawn(e.now()); err != nil {
			release()
			return nil, err
		}
	}
	return release, nil
}

func (e *Env) reserveWorker(key, parent string, resumed bool) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if s := e.sessions[parent]; s != nil {
		if !resumed && s.role == pb.SessionRole_SESSION_ROLE_WORKER && !e.team.AllowWorkerSpawn {
			return "", protocol.Errorf(protocol.CodeForbidden, "workers cannot start workers on this machine ([team] allow_worker_spawn)")
		}
		// Keep the limit attached to the same Leader when its agent ID changes.
		parent = s.key
	}
	if resumed {
		return parent, nil
	}
	all, under := 0, 0
	for pendingKey, pendingParent := range e.workerStarts {
		if e.byKey[pendingKey] == nil {
			all++
			if pendingParent == parent {
				under++
			}
		}
	}
	for _, s := range e.sessions {
		if s.role == pb.SessionRole_SESSION_ROLE_WORKER && !s.closed {
			all++
			if s.parentSession == parent {
				under++
			}
		}
	}
	if e.team.MaxWorkers > 0 && all >= e.team.MaxWorkers {
		return "", protocol.Errorf(protocol.CodeForbidden, "%d workers are running or starting on this machine, its limit ([team] max_workers)", all)
	}
	if e.team.MaxWorkersPerLeader > 0 && under >= e.team.MaxWorkersPerLeader {
		return "", protocol.Errorf(protocol.CodeForbidden, "this leader has %d workers running or starting, the limit ([team] max_workers_per_leader)", under)
	}
	e.workerStarts[key] = parent
	return parent, nil
}
