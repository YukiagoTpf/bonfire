package daemon

import (
	"strings"
	"testing"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestTeamGuidesTeachLedgerCommands(t *testing.T) {
	for _, tt := range []struct {
		name     string
		role     pb.SessionRole
		commands []string
	}{
		{"Smith", pb.SessionRole_SESSION_ROLE_KEEPER, []string{
			"bonfire project notes", "bonfire project log", "bonfire project note add", "bonfire project note edit", "bonfire project add",
		}},
		{"Leader", pb.SessionRole_SESSION_ROLE_LEADER, []string{
			"bonfire task state", "bonfire task criteria add", "bonfire task criteria met", "bonfire task criteria tools", "bonfire task evidence",
		}},
		{"Fire Keeper", pb.SessionRole_SESSION_ROLE_FIRE_KEEPER, []string{
			"bonfire fleet", "bonfire project notes", "bonfire project log", "bonfire handoff",
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			guide := teamGuide(tt.role)
			for _, cmd := range tt.commands {
				if !strings.Contains(guide, cmd) {
					t.Errorf("guide is missing %q", cmd)
				}
			}
		})
	}
}
