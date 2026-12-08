package claude

import (
	"encoding/json"
	"strings"
	"testing"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const (
	askInput = `{"session_id":"s1","transcript_path":"/home/me/.claude/projects/p/s1.jsonl","cwd":"/home/me/proj",
		"hook_event_name":"PreToolUse","permission_mode":"default","tool_name":"AskUserQuestion","tool_use_id":"toolu_ask",
		"tool_input":{"questions":[{"question":"Pick a color","header":"Color","multiSelect":false,
			"options":[{"label":"Red","description":"Choose red"},{"label":"Blue","description":"Choose blue"}]}]}}`
	planInput = `{"session_id":"s1","hook_event_name":"PermissionRequest","permission_mode":"plan","tool_name":"ExitPlanMode",
		"tool_input":{"plan":"Run touch plan-test.txt\n","planFilePath":"/home/me/.claude/plans/p.md"}}`
	bashInput = `{"session_id":"s1","hook_event_name":"PermissionRequest","permission_mode":"default","tool_name":"Bash",
		"tool_input":{"command":"npm run migrate","description":"Run migrations"},
		"permission_suggestions":[{"type":"addRules","rules":[{"toolName":"Bash","ruleContent":"npm run migrate"}],"behavior":"allow","destination":"localSettings"}]}`
)

var ref = &pb.SessionRef{MachineId: "m1", EnvId: "native", SessionId: "claude:s1"}

func decode(t *testing.T, s string) *HookInput {
	t.Helper()
	in, err := DecodeHook([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return in
}

// output decodes hookSpecificOutput for assertions.
func output(t *testing.T, b []byte) map[string]any {
	t.Helper()
	var m map[string]map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("bad output %s: %v", b, err)
	}
	return m["hookSpecificOutput"]
}

func TestHookSettingsAreScopedCommands(t *testing.T) {
	b, err := HookSettings(`"/opt/bonfire/bonfire" hook --agent claude --event`)
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Hooks map[string][]struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Command string `json:"command"`
				Timeout int    `json:"timeout"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	pre := s.Hooks[EventPreToolUse][0]
	if pre.Matcher != "AskUserQuestion" || !strings.HasSuffix(pre.Hooks[0].Command, " PreToolUse") || pre.Hooks[0].Timeout != blockingTimeoutSec {
		t.Fatalf("PreToolUse hook %+v", pre)
	}
	if s.Hooks[EventStop][0].Hooks[0].Timeout != reportTimeoutSec {
		t.Fatal("report-only hooks must have a short timeout")
	}
}

func TestQuestionInteractionAndAnswer(t *testing.T) {
	in := decode(t, askInput)
	if !in.NeedsAnswer() {
		t.Fatal("AskUserQuestion needs an answer")
	}
	it := in.Interaction(ref, "attempt-1")
	q := it.GetQuestion().GetQuestions()
	if len(q) != 1 || q[0].GetQuestion() != "Pick a color" || len(q[0].GetOptions()) != 2 || it.Title != "Pick a color" {
		t.Fatalf("interaction %v", it)
	}
	// The id depends on tool_use_id, not on the hook attempt.
	if it.Id != in.Interaction(ref, "attempt-2").Id {
		t.Fatal("PreToolUse interaction id must be stable across attempts")
	}

	out, err := in.EncodeResolution(&pb.Resolution{Decision: &pb.Resolution_Answers{Answers: &pb.Answers{
		Answers: []*pb.Answer{{Question: "Pick a color", Selected: []string{"Blue"}, Text: "navy if possible"}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	o := output(t, out)
	upd := o["updatedInput"].(map[string]any)
	if o["permissionDecision"] != "allow" || upd["answers"].(map[string]any)["Pick a color"] != "Blue, navy if possible" || upd["questions"] == nil {
		t.Fatalf("output %s", out)
	}
}

func TestPreviewHookAnnotations(t *testing.T) {
	const payload = `{"session_id":"s1","transcript_path":"/home/me/project/s1.jsonl","cwd":"/home/me/project",
		"hook_event_name":"PreToolUse","permission_mode":"default","tool_name":"AskUserQuestion","tool_use_id":"toolu_preview",
		"tool_input":{"questions":[{"question":"Pick a layout","header":"Layout","multiSelect":false,
			"options":[{"label":"One","description":"First","preview":"one\n   first"},{"label":"Two","description":"Second","preview":"two\n   second"}]}]}}`
	in := decode(t, payload)
	for _, note := range []string{"", "  use the compact spacing\n  "} {
		out, err := in.EncodeResolution(&pb.Resolution{Decision: &pb.Resolution_Answers{Answers: &pb.Answers{
			Answers: []*pb.Answer{answer("Pick a layout", note, "Two")},
		}}})
		if err != nil {
			t.Fatal(err)
		}
		u := output(t, out)["updatedInput"].(map[string]any)
		annotations, _ := u["annotations"].(map[string]any)
		a, _ := annotations["Pick a layout"].(map[string]any)
		notes, _ := a["notes"].(string)
		if u["answers"].(map[string]any)["Pick a layout"] != "Two" || a["preview"] != "two\n   second" || notes != strings.TrimSpace(note) {
			t.Errorf("note %q: output %s", note, out)
		}
	}
}

func TestPreviewMultiSelectCardAndHook(t *testing.T) {
	const payload = `{"session_id":"s1","hook_event_name":"PreToolUse","tool_name":"AskUserQuestion","tool_use_id":"toolu_multi",
		"tool_input":{"questions":[{"question":"Pick layouts","header":"Layouts","multiSelect":true,
			"options":[{"label":"One","description":"First","preview":"one"},{"label":"Two","description":"Second","preview":"two"}]}]}}`
	in := decode(t, payload)
	q := in.Interaction(ref, "a1").GetQuestion().GetQuestions()[0]
	if !q.MultiSelect || q.Options[0].Description != "First" || q.Options[0].Preview != "" || q.Options[1].Preview != "" {
		t.Errorf("multi-select card %v", q)
	}
	out, err := in.EncodeResolution(&pb.Resolution{Decision: &pb.Resolution_Answers{Answers: &pb.Answers{
		Answers: []*pb.Answer{answer("Pick layouts", "also three", "One", "Two")},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	u := output(t, out)["updatedInput"].(map[string]any)
	if u["annotations"] != nil || u["answers"].(map[string]any)["Pick layouts"] != "One, Two, also three" {
		t.Errorf("multi-select output %s", out)
	}
}

func TestPlanApproveSetsMode(t *testing.T) {
	in := decode(t, planInput)
	it := in.Interaction(ref, "a1")
	if it.GetPlan().GetPlanMarkdown() != "Run touch plan-test.txt\n" {
		t.Fatalf("plan %v", it)
	}
	// PermissionRequest has no tool_use_id: the hook attempt keeps ids distinct.
	if it.Id == in.Interaction(ref, "a2").Id {
		t.Fatal("PermissionRequest ids must differ per attempt")
	}
	out, err := in.EncodeResolution(&pb.Resolution{Decision: &pb.Resolution_Plan{Plan: &pb.PlanDecision{Approve: true, Mode: pb.PlanMode_PLAN_MODE_ACCEPT_EDITS}}})
	if err != nil {
		t.Fatal(err)
	}
	dec := output(t, out)["decision"].(map[string]any)
	perm := dec["updatedPermissions"].([]any)[0].(map[string]any)
	if dec["behavior"] != "allow" || perm["type"] != "setMode" || perm["mode"] != "acceptEdits" || dec["updatedInput"] == nil {
		t.Fatalf("output %s", out)
	}

	out, _ = in.EncodeResolution(&pb.Resolution{Decision: &pb.Resolution_Plan{Plan: &pb.PlanDecision{Feedback: "use a temp dir"}}})
	dec = output(t, out)["decision"].(map[string]any)
	if dec["behavior"] != "deny" || dec["message"] != "use a temp dir" {
		t.Fatalf("reject output %s", out)
	}
}

func TestPermissionScopes(t *testing.T) {
	in := decode(t, bashInput)
	it := in.Interaction(ref, "a1")
	if it.GetPermission().GetSummary() != "npm run migrate" || it.Title != "Bash: npm run migrate" {
		t.Fatalf("interaction %v", it)
	}
	out, _ := in.EncodeResolution(&pb.Resolution{Decision: &pb.Resolution_Permission{Permission: &pb.PermissionDecision{Allow: true}}})
	if dec := output(t, out)["decision"].(map[string]any); dec["behavior"] != "allow" || dec["updatedPermissions"] != nil {
		t.Fatalf("allow once %s", out)
	}
	out, _ = in.EncodeResolution(&pb.Resolution{Decision: &pb.Resolution_Permission{Permission: &pb.PermissionDecision{Allow: true, Scope: pb.PermissionScope_PERMISSION_SCOPE_SESSION}}})
	rule := output(t, out)["decision"].(map[string]any)["updatedPermissions"].([]any)[0].(map[string]any)
	if rule["destination"] != "session" || rule["type"] != "addRules" {
		t.Fatalf("session rules must be scoped to the session: %s", out)
	}
	out, _ = in.EncodeResolution(&pb.Resolution{Decision: &pb.Resolution_Permission{Permission: &pb.PermissionDecision{}}})
	if dec := output(t, out)["decision"].(map[string]any); dec["behavior"] != "deny" || dec["message"] == "" {
		t.Fatalf("deny %s", out)
	}
}

func TestHandBackPrintsNothing(t *testing.T) {
	for _, s := range []string{askInput, planInput, bashInput} {
		out, err := decode(t, s).EncodeResolution(&pb.Resolution{Decision: &pb.Resolution_HandBack{HandBack: &pb.HandBack{}}})
		if err != nil || out != nil {
			t.Fatalf("hand back: %s, %v", out, err)
		}
	}
}

// A command that cannot be undone marks the card itself: Claude's options
// never say so.
func TestPermissionDestructive(t *testing.T) {
	if p := decode(t, bashInput).Interaction(ref, "a1").GetPermission(); p.GetDestructive() || p.GetDestructiveReason() != "" {
		t.Fatalf("npm run migrate marked destructive: %v", p)
	}
	in := decode(t, strings.Replace(bashInput, "npm run migrate", "rm -rf build", 1))
	p := in.Interaction(ref, "a1").GetPermission()
	if !p.GetDestructive() || p.GetDestructiveReason() == "" || p.GetSummary() != "rm -rf build" {
		t.Fatalf("rm -rf build not destructive: %v", p)
	}
}
