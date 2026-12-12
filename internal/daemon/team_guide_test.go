package daemon

import (
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestTeamGuidesTeachCommands(t *testing.T) {
	for _, tt := range []struct {
		name     string
		role     pb.SessionRole
		commands []string
	}{
		{"Keeper", pb.SessionRole_SESSION_ROLE_KEEPER, []string{
			"bonfire team spawn", "bonfire team status", "bonfire team wait", "bonfire team send",
			"bonfire team answer", "bonfire team escalate", "bonfire team brief", "bonfire team stop", "--json",
			"bonfire project notes", "bonfire project log", "bonfire project note add", "bonfire project note edit", "bonfire project add",
		}},
		{"Leader", pb.SessionRole_SESSION_ROLE_LEADER, []string{
			"bonfire team spawn --role worker", "bonfire team status", "bonfire team wait", "bonfire team send",
			"bonfire team answer", "bonfire team escalate", "bonfire team brief", "bonfire team stop", "bonfire team done", "--json",
			"bonfire task state", "bonfire task criteria add", "bonfire task criteria met", "bonfire task criteria tools", "bonfire task evidence",
		}},
		{"Fire Keeper", pb.SessionRole_SESSION_ROLE_FIRE_KEEPER, []string{
			"bonfire fleet", "bonfire project notes", "bonfire project log", "bonfire handoff", "--json",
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

func TestInjectedToolManualsAvoidSteering(t *testing.T) {
	for name, body := range map[string]string{
		"share manual":  agent.ShareHint("bonfire share"),
		"share receipt": ShareLine(&pb.Attachment{Name: "report.pdf", Mime: "application/pdf"}),
		"Keeper":        teamGuide(pb.SessionRole_SESSION_ROLE_KEEPER),
		"Leader":        teamGuide(pb.SessionRole_SESSION_ROLE_LEADER),
		"Fire Keeper":   teamGuide(pb.SessionRole_SESSION_ROLE_FIRE_KEEPER),
	} {
		t.Run(name, func(t *testing.T) {
			for _, phrase := range []string{
				"手机", "phone", "keep replies short", "plan first", "do not write code",
				"one leader per piece", "two or three lines", "ask first", "是用户要的",
			} {
				if strings.Contains(strings.ToLower(body), phrase) {
					t.Errorf("injected text contains %q", phrase)
				}
			}
		})
	}
}
