package hub

import (
	"testing"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestF18Rev4HubDiscoveryHoldExpires(t *testing.T) {
	for _, trigger := range []string{"sweep", "report"} {
		t.Run(trigger, func(t *testing.T) {
			h := newTestHub(t)
			d := h.connect(t)
			const id = "codex:leader"
			row := troubleRow(id, pb.HostStatus_HOST_STATUS_WORKING)
			row.Agent, row.PaneId = "codex", "p1"
			troubleReport(h, row)
			reportItems(d, t, id, "", "1", []*pb.Item{{
				TsMs: h.now().UnixMilli(), TurnStart: true, Role: pb.Role_ROLE_USER, Kind: pb.ItemKind_ITEM_KIND_TEXT, Text: "Check the logs.",
			}})
			key := h.skey(id)
			h.mu.Lock()
			s := h.sessions[key].sum
			s.Role = pb.SessionRole_SESSION_ROLE_LEADER
			err := h.createTaskLocked(s, "Check the logs")
			h.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			d.disconnect()
			h.connect(t)
			flap := &pb.SessionsReport{EnvId: "native", UnverifiedCodexFolders: []string{row.Cwd}}
			applyPaneReport(h, flap)
			h.clock.add(6*time.Minute - time.Second)
			h.sweep()
			if s := liveSummary(t, h, id); s.GetHostStatus() != pb.HostStatus_HOST_STATUS_PANE_UNVERIFIED ||
				s.GetTurnStartedAtMs() == 0 || s.GetTrouble() != nil {
				t.Fatalf("leader lost its hold before the ceiling: %v", s)
			}
			h.clock.add(time.Second)
			if trigger == "sweep" {
				h.sweep() // The daemon may suppress identical reports.
			} else {
				applyPaneReport(h, flap)
			}
			if s := liveSummary(t, h, id); s.GetHostStatus() != pb.HostStatus_HOST_STATUS_NOT_RUNNING ||
				s.GetTurnStartedAtMs() != 0 || s.GetTrouble() != nil {
				t.Fatalf("leader did not end quietly at the ceiling: %v", s)
			}
			turns, err := h.store.Turns(key, 0, 1)
			if err != nil || len(turns) != 1 || turns[0].GetState() != pb.TurnState_TURN_STATE_INTERRUPTED {
				t.Fatalf("ended turn: %v, %v", turns, err)
			}
			h.mu.Lock()
			state := h.findTaskLocked(key).GetState()
			h.mu.Unlock()
			if state != pb.TaskState_TASK_STATE_DONE {
				t.Fatalf("task state = %v, want DONE", state)
			}
		})
	}
}
