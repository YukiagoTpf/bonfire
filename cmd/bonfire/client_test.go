package main

import (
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
