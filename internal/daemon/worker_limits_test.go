package daemon

import (
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestOrch2WorkerLimits(t *testing.T) {
	s := newCoreScenario(t)
	m := s.machineWithTeam("lab", TeamConfig{MaxWorkers: 2, MaxWorkersPerLeader: 1, MaxSpawnsPerDay: 5})
	a := s.app("owner")
	a.ready(m)
	request := func(parent string) *pb.Envelope {
		role := pb.SessionRole_SESSION_ROLE_LEADER
		if parent != "" {
			role = pb.SessionRole_SESSION_ROLE_WORKER
		}
		return &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
			MachineId: m.id, EnvId: scenarioEnv, Cwd: m.cwd, Launcher: scenarioLauncher, Role: role, ParentSessionId: parent,
		}}}
	}
	leader := func() string { return a.call(request("")).GetSessionSummary().GetRef().GetSessionId() }
	l1, l2, l3 := leader(), leader(), leader()
	results := make(chan error, 2)
	for range 2 {
		go func() { _, err := a.request(request(l1)); results <- err }()
	}
	wins := 0
	for range 2 {
		if err := <-results; err == nil {
			wins++
		} else if protocol.CodeOf(err) != protocol.CodeForbidden || !strings.Contains(err.Error(), "max_workers_per_leader") {
			t.Fatal(err)
		}
	}
	if wins != 1 {
		t.Fatalf("admitted %d workers under one leader", wins)
	}
	a.call(request(l2))
	for _, tc := range []struct{ parent, setting string }{{l3, "max_workers"}, {"", "max_spawns_per_day"}} {
		if _, err := a.request(request(tc.parent)); protocol.CodeOf(err) != protocol.CodeForbidden || !strings.Contains(err.Error(), tc.setting) {
			t.Fatalf("missing %s: %v", tc.setting, err)
		}
	}
}
