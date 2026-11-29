package main

import (
	"strings"
	"testing"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestResolution(t *testing.T) {
	q := &pb.Interaction{Content: &pb.Interaction_Question{Question: &pb.Questions{Questions: []*pb.Question{
		{Question: "Color?", Options: []*pb.QuestionOption{{Label: "Red"}, {Label: "Blue"}}},
		{Question: "Sizes?", MultiSelect: true, Options: []*pb.QuestionOption{{Label: "S"}, {Label: "M"}}},
	}}}}
	r, err := resolution(q, []string{"blue", "S, M"})
	if err != nil {
		t.Fatal(err)
	}
	a := r.GetAnswers().GetAnswers()
	if a[0].Selected[0] != "Blue" || len(a[1].Selected) != 2 {
		t.Fatalf("answers %v", a)
	}
	r, _ = resolution(q, []string{"green", "S"})
	if r.GetAnswers().GetAnswers()[0].Text != "green" {
		t.Fatal("an unknown label is free text")
	}
	if _, err := resolution(q, []string{"blue"}); err == nil {
		t.Fatal("one answer per question")
	}

	plan := &pb.Interaction{Content: &pb.Interaction_Plan{Plan: &pb.PlanReview{}}}
	r, _ = resolution(plan, []string{"approve", "accept-edits"})
	if p := r.GetPlan(); !p.Approve || p.Mode != pb.PlanMode_PLAN_MODE_ACCEPT_EDITS {
		t.Fatalf("plan %v", p)
	}
	perm := &pb.Interaction{Content: &pb.Interaction_Permission{Permission: &pb.PermissionRequest{}}}
	r, _ = resolution(perm, []string{"always"})
	if p := r.GetPermission(); !p.Allow || p.Scope != pb.PermissionScope_PERMISSION_SCOPE_SESSION {
		t.Fatalf("permission %v", p)
	}
	// Codex keeps a rule for good.
	codexPerm := &pb.Interaction{Content: &pb.Interaction_Permission{Permission: &pb.PermissionRequest{
		Scopes: []pb.PermissionScope{pb.PermissionScope_PERMISSION_SCOPE_ONCE, pb.PermissionScope_PERMISSION_SCOPE_ALWAYS}}}}
	r, _ = resolution(codexPerm, []string{"always"})
	if p := r.GetPermission(); !p.Allow || p.Scope != pb.PermissionScope_PERMISSION_SCOPE_ALWAYS {
		t.Fatalf("permission %v", p)
	}
	r, _ = resolution(codexPerm, []string{"deny", "not", "there"})
	if p := r.GetPermission(); p.Allow || p.Message != "not there" {
		t.Fatalf("permission %v", p)
	}
	dlg := &pb.Interaction{Content: &pb.Interaction_Dialog{Dialog: &pb.Dialog{Rev: "r1", Options: []*pb.DialogOption{{Key: "1", Label: "Yes"}, {Key: "2", Label: "No"}}}}}
	r, _ = resolution(dlg, []string{"no"})
	if d := r.GetDialog(); d.OptionKey != "2" || d.Rev != "r1" {
		t.Fatalf("dialog %v", d)
	}
	r, _ = resolution(dlg, []string{"handback"})
	if r.GetHandBack() == nil {
		t.Fatal("handback")
	}
}

// A destructive card is allowed once or denied, never for the session or
// for good.
func TestResolutionDestructiveOnlyOnce(t *testing.T) {
	ix := &pb.Interaction{Content: &pb.Interaction_Permission{Permission: &pb.PermissionRequest{
		ToolName: "Bash", Summary: "rm -rf build", Destructive: true, DestructiveReason: "「rm -rf build」会递归或强制删除文件",
		Scopes: []pb.PermissionScope{pb.PermissionScope_PERMISSION_SCOPE_ONCE, pb.PermissionScope_PERMISSION_SCOPE_SESSION, pb.PermissionScope_PERMISSION_SCOPE_ALWAYS},
	}}}
	for _, a := range []string{"session", "always"} {
		if _, err := resolution(ix, []string{a}); err == nil {
			t.Errorf("%s on a destructive card was accepted", a)
		}
	}
	for _, a := range []string{"allow", "deny"} {
		if _, err := resolution(ix, []string{a}); err != nil {
			t.Errorf("%s: %v", a, err)
		}
	}
}

// A card that does not offer allow_once (e.g. Codex network approvals or a
// runtime card with no options) refuses plain "allow" with the choices it
// actually has instead of letting the daemon reject "once".
func TestResolutionPermissionWithoutOnce(t *testing.T) {
	codexNet := &pb.Interaction{
		Via: pb.InteractionVia_INTERACTION_VIA_RUNTIME,
		Content: &pb.Interaction_Permission{Permission: &pb.PermissionRequest{
			ToolName: "network",
			Summary:  "example.com",
			Scopes:   []pb.PermissionScope{pb.PermissionScope_PERMISSION_SCOPE_ALWAYS},
			Options: []*pb.PermissionOption{
				{Id: "host", Label: "Allow host", Kind: "allow_always"},
				{Id: "deny", Label: "Deny", Kind: "deny_once"},
			},
		}},
	}
	if _, err := resolution(codexNet, []string{"allow"}); err == nil {
		t.Fatal(`plain "allow" on an allow_always-only card should fail`)
	} else if !strings.Contains(err.Error(), "always") {
		t.Fatalf(`error %q should name "always"`, err)
	}
	if r, err := resolution(codexNet, []string{"always"}); err != nil {
		t.Fatalf("always: %v", err)
	} else if r.GetPermission().GetScope() != pb.PermissionScope_PERMISSION_SCOPE_ALWAYS {
		t.Fatalf("always scope = %v", r.GetPermission().GetScope())
	}
	if r, err := resolution(codexNet, []string{"deny"}); err != nil || r.GetPermission().GetAllow() {
		t.Fatalf("deny: %v, %v", r, err)
	}

	both := &pb.Interaction{
		Via: pb.InteractionVia_INTERACTION_VIA_RUNTIME,
		Content: &pb.Interaction_Permission{Permission: &pb.PermissionRequest{
			ToolName: "exec",
			Options: []*pb.PermissionOption{
				{Id: "s", Kind: "allow_session"},
				{Id: "a", Kind: "allow_always"},
				{Id: "d", Kind: "deny_once"},
			},
		}},
	}
	if _, err := resolution(both, []string{"allow"}); err == nil {
		t.Fatal(`plain "allow" on session+always card should fail`)
	} else if !strings.Contains(err.Error(), "session") || !strings.Contains(err.Error(), "always") {
		t.Fatalf(`error %q should name "session" and "always"`, err)
	}
	if r, err := resolution(both, []string{"always"}); err != nil {
		t.Fatalf("always without Scopes mirror: %v", err)
	} else if r.GetPermission().GetScope() != pb.PermissionScope_PERMISSION_SCOPE_ALWAYS {
		t.Fatalf("always scope = %v, want ALWAYS", r.GetPermission().GetScope())
	}

	noOptions := &pb.Interaction{
		Via:     pb.InteractionVia_INTERACTION_VIA_RUNTIME,
		Content: &pb.Interaction_Permission{Permission: &pb.PermissionRequest{ToolName: "run_command"}},
	}
	if _, err := resolution(noOptions, []string{"allow"}); err == nil {
		t.Fatal(`plain "allow" on a runtime card with no options should fail`)
	} else if !strings.Contains(err.Error(), "deny") || strings.Contains(err.Error(), "always") || strings.Contains(err.Error(), "session") {
		t.Fatalf(`error %q should name only "deny"`, err)
	}

	sessionOnly := &pb.Interaction{
		Via: pb.InteractionVia_INTERACTION_VIA_HOOK,
		Content: &pb.Interaction_Permission{Permission: &pb.PermissionRequest{
			ToolName: "Bash",
			Scopes:   []pb.PermissionScope{pb.PermissionScope_PERMISSION_SCOPE_SESSION},
		}},
	}
	if _, err := resolution(sessionOnly, []string{"allow"}); err == nil {
		t.Fatal(`plain "allow" on a session-only hook card should fail`)
	} else if !strings.Contains(err.Error(), "session") {
		t.Fatalf(`error %q should name "session"`, err)
	}

	destructiveAlwaysOnly := &pb.Interaction{
		Via: pb.InteractionVia_INTERACTION_VIA_RUNTIME,
		Content: &pb.Interaction_Permission{Permission: &pb.PermissionRequest{
			ToolName:    "Bash",
			Summary:     "rm -rf build",
			Destructive: true,
			Options: []*pb.PermissionOption{
				{Id: "a", Kind: "allow_always"},
				{Id: "d", Kind: "deny_once"},
			},
		}},
	}
	if _, err := resolution(destructiveAlwaysOnly, []string{"allow"}); err == nil {
		t.Fatal(`plain "allow" on a destructive card without allow_once should fail`)
	} else if strings.Contains(err.Error(), "always") || !strings.Contains(err.Error(), "deny") {
		t.Fatalf(`error %q should not offer "always" on a destructive card`, err)
	}
}
