package hub

import (
	"context"
	"testing"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func restartTestHerdr(h *testHub, down pb.EnvStatus) {
	h.herdrInstance = ledgerID()
	h.mu.Lock()
	d := h.daemons[h.dev.ID]
	h.mu.Unlock()
	for _, status := range []pb.EnvStatus{down, pb.EnvStatus_ENV_STATUS_ONLINE} {
		d.HandleEvent(context.Background(), &pb.Envelope{Body: &pb.Envelope_EnvUpdate{EnvUpdate: &pb.EnvUpdate{
			Env: &pb.EnvInfo{EnvId: "native", HostKind: herdrHostKind, Status: status},
		}}})
	}
}

func TestF18HealthyInterruptionsStandAlone(t *testing.T) {
	for _, separate := range []bool{false, true} {
		name := "same report"
		if separate {
			name = "separate reports at the same time"
		}
		t.Run(name, func(t *testing.T) {
			h := newTestHub(t)
			h.connect(t)
			a := troubleRow("a", pb.HostStatus_HOST_STATUS_WORKING)
			b := troubleRow("b", pb.HostStatus_HOST_STATUS_WORKING)
			troubleReport(h, a, b)
			if separate {
				troubleReport(h, b)
			}
			troubleReport(h)
			for _, row := range []*pb.DaemonSession{a, b} {
				s := liveSummary(t, h, row.SessionId)
				tr := s.GetTrouble()
				if tr.GetKind() != interruptedTrouble || tr.GetBatchId() != "" || tr.GetBatchSize() > 1 ||
					s.GetAttention() != pb.Attention_ATTENTION_WAITING_ON_YOU {
					t.Errorf("%s did not get its own ask: %v", row.SessionId, tr)
				}
			}
		})
	}
}

func TestF18Rev3DiscoveryMatchesWindowsDirectory(t *testing.T) {
	h := newTestHub(t)
	connect := func() *fakeDaemon {
		return h.connectWith(t, func(hello *pb.DaemonHello) {
			for _, env := range hello.Envs {
				if env.EnvId == "native" {
					env.Os = "windows"
				}
			}
		})
	}
	d := connect()
	old := troubleRow("codex:old", pb.HostStatus_HOST_STATUS_WORKING)
	old.Agent, old.Cwd, old.PaneId = "codex", `C:\work\repo\.\`, "p1"
	troubleReport(h, old)
	d.disconnect()
	d = connect()
	newClaim := troubleRow("codex:new", pb.HostStatus_HOST_STATUS_PANE_UNVERIFIED)
	newClaim.Agent, newClaim.Cwd = "codex", "C:/work/repo"
	ev := sessionsReport(newClaim)
	ev.GetSessionsReport().UnverifiedCodexFolders = []string{"c:/work/repo"}
	d.send(t, ev)
	waitFor(t, "new daemon report", func() bool { return h.fleet.session(h.keyOf(newClaim.SessionId)) != nil })
	s := h.fleet.session(h.keyOf(old.SessionId))
	if s.GetHostStatus() != pb.HostStatus_HOST_STATUS_PANE_UNVERIFIED || s.GetPaneId() != "" || s.GetTrouble() != nil {
		t.Fatalf("matching Windows directory did not hold the old session: %v", s)
	}
}

func TestF18HerdrRestartMakesItsOwnBatch(t *testing.T) {
	h := newTestHub(t)
	h.connect(t)
	a := troubleRow("a", pb.HostStatus_HOST_STATUS_WORKING)
	b := troubleRow("b", pb.HostStatus_HOST_STATUS_WORKING)
	c := troubleRow("c", pb.HostStatus_HOST_STATUS_WORKING)
	d := troubleRow("d", pb.HostStatus_HOST_STATUS_WORKING)
	troubleReport(h, a, b, c, d)
	restartTestHerdr(h, pb.EnvStatus_ENV_STATUS_HOST_DOWN)
	troubleReport(h, c, d)
	first := liveSummary(t, h, "a").GetTrouble()
	h.clock.add(3 * time.Second)
	restartTestHerdr(h, pb.EnvStatus_ENV_STATUS_HOST_STARTING)
	fresh := troubleRow("fresh", pb.HostStatus_HOST_STATUS_WORKING)
	troubleReport(h, c, d, fresh)
	troubleReport(h)
	second := liveSummary(t, h, "c").GetTrouble()
	if first.GetBatchId() == "" || second.GetBatchId() == "" || first.GetBatchId() == second.GetBatchId() {
		t.Fatalf("two herdr recoveries shared a batch: %v / %v", first, second)
	}
	for id, batch := range map[string]string{"a": first.GetBatchId(), "b": first.GetBatchId(), "c": second.GetBatchId(), "d": second.GetBatchId()} {
		tr := liveSummary(t, h, id).GetTrouble()
		if tr.GetKind() != interruptedTrouble || tr.GetBatchId() != batch || tr.GetBatchSize() != 2 {
			t.Errorf("%s: restart batch = %v", id, tr)
		}
	}
	if tr := liveSummary(t, h, "fresh").GetTrouble(); tr.GetKind() != interruptedTrouble || tr.GetBatchId() != "" || tr.GetBatchSize() > 1 {
		t.Fatalf("session started after recovery joined the batch: %v", tr)
	}
}

func TestF18UnverifiedSessionDisappearsWithoutInterruption(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		name := "absent"
		if explicit {
			name = "reported stopped"
		}
		t.Run(name, func(t *testing.T) {
			h := newTestHub(t)
			d := h.connect(t)
			row := troubleRow("codex:a", pb.HostStatus_HOST_STATUS_WORKING)
			row.Agent = "codex"
			report := func(rows ...*pb.DaemonSession) {
				applyPaneReport(h, &pb.SessionsReport{
					EnvId: "native", Sessions: rows, HerdrInstanceId: h.herdrInstance, DefaultCodexPaneAttribution: true,
				})
			}
			h.herdrInstance = "initial-herdr"
			report(row)
			reportItems(d, t, row.SessionId, "", "1", []*pb.Item{{
				TurnStart: true, Role: pb.Role_ROLE_USER, Kind: pb.ItemKind_ITEM_KIND_TEXT, Text: "Check the logs.",
			}})
			row.HostStatus = pb.HostStatus_HOST_STATUS_PANE_UNVERIFIED
			report(row)
			if s := liveSummary(t, h, row.SessionId); s.GetTrouble() != nil || s.HostStatus != row.HostStatus {
				t.Fatalf("unverified session: %v", s)
			}
			restartTestHerdr(h, pb.EnvStatus_ENV_STATUS_HOST_DOWN)
			if explicit {
				row.HostStatus = pb.HostStatus_HOST_STATUS_NOT_RUNNING
				report(row)
			} else {
				report()
			}
			s := liveSummary(t, h, row.SessionId)
			if s.HostStatus != pb.HostStatus_HOST_STATUS_NOT_RUNNING || s.GetTrouble() != nil {
				t.Fatalf("unverified session opened an interruption ask on exit: %v", s)
			}
		})
	}
}
