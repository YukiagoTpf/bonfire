package hub

import (
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func applyPaneReport(h *testHub, r *pb.SessionsReport) {
	h.mu.Lock()
	d := h.daemons[h.dev.ID]
	h.mu.Unlock()
	h.sessionsReport(d, r)
}

func TestFooterUnverifiedDisappearanceRaisesTrouble(t *testing.T) {
	for _, evidence := range []string{"open turn", "pending card"} {
		t.Run(evidence, func(t *testing.T) {
			h := newTestHub(t)
			d := h.connect(t)
			const id = "codex:footer"
			row := troubleRow(id, pb.HostStatus_HOST_STATUS_WORKING)
			row.Agent, row.PaneId = "codex", "p1"
			report := func(rows ...*pb.DaemonSession) {
				applyPaneReport(h, &pb.SessionsReport{EnvId: "native", Sessions: rows})
			}
			report(row)
			switch evidence {
			case "open turn":
				reportItems(d, t, id, "", "1", []*pb.Item{{
					TsMs: h.now().UnixMilli(), TurnStart: true, Role: pb.Role_ROLE_USER, Kind: pb.ItemKind_ITEM_KIND_TEXT, Text: "Check the logs.",
				}})
			case "pending card":
				d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
					EnvId: "native", Interaction: &pb.Interaction{Id: "q", Session: &pb.SessionRef{SessionId: id}, Via: pb.InteractionVia_INTERACTION_VIA_SCREEN},
				}}})
				waitFor(t, "pending card", func() bool { return h.fleet.ix("q") != nil })
			}
			row.HostStatus, row.PaneId = pb.HostStatus_HOST_STATUS_PANE_UNVERIFIED, ""
			report(row)
			s := liveSummary(t, h, id)
			if evidence == "open turn" && s.GetTurnStartedAtMs() == 0 || evidence == "pending card" && s.GetPendingInteractions() == 0 {
				t.Fatalf("missing %s evidence: %v", evidence, s)
			}
			report()
			s = liveSummary(t, h, id)
			if s.GetHostStatus() != pb.HostStatus_HOST_STATUS_NOT_RUNNING || s.GetTrouble().GetKind() != interruptedTrouble {
				t.Fatalf("footer session disappeared without interruption trouble: %v", s)
			}
		})
	}
}

func TestFooterPaneContinuationAfterHerdrRestart(t *testing.T) {
	h := newTestHub(t)
	d := h.connect(t)
	report := func(instance string, row *pb.DaemonSession) {
		r := &pb.SessionsReport{EnvId: "native", Sessions: []*pb.DaemonSession{row}}
		// Older hubs infer continuation from the pane alone. Include the
		// restart evidence on versions that accept it.
		msg := r.ProtoReflect()
		if fd := msg.Descriptor().Fields().ByName("herdr_instance_id"); fd != nil {
			msg.Set(fd, protoreflect.ValueOfString(instance))
		}
		applyPaneReport(h, r)
	}
	old := troubleRow("codex:old", pb.HostStatus_HOST_STATUS_WORKING)
	old.Agent, old.PaneId = "codex", "p1"
	report("server-a", old)
	reportItems(d, t, old.SessionId, "", "1", []*pb.Item{{
		Role: pb.Role_ROLE_USER, Kind: pb.ItemKind_ITEM_KIND_TEXT, Text: "Check the logs.",
	}})
	next := troubleRow("codex:new", pb.HostStatus_HOST_STATUS_WORKING)
	next.Agent, next.PaneId = "codex", old.PaneId
	report("server-b", next)
	s := liveSummary(t, h, old.SessionId)
	if s.GetHostStatus() != pb.HostStatus_HOST_STATUS_NOT_RUNNING || s.GetContinuedBy() != next.SessionId || s.GetTrouble() != nil {
		t.Fatalf("footer session did not continue on its old pane: %v", s)
	}
}
