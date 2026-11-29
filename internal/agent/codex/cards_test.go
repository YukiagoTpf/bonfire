package codex

import (
	"errors"
	"strings"
	"testing"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/screen"
)

// Screens recorded from Codex 0.166 in herdr (paths replaced).

func TestApprovalExecCard(t *testing.T) {
	d := screenOf(t, "approval_exec_prefix").Dialog
	if d == nil || d.Approval == nil {
		t.Fatalf("no approval: %+v", d)
	}
	a := d.Approval
	if a.Tool != "exec" || a.Summary != "touch ../outside.txt" ||
		a.Reason != "Do you approve running touch ../outside.txt outside the sandbox?" {
		t.Fatalf("approval %+v", a)
	}
	if a.Once != "1" || a.Deny != "" || a.DenyAndTell != "3" || len(a.Grants) != 1 {
		t.Fatalf("options %+v", a)
	}
	g := a.Grants[0]
	if g.Key != "2" || g.Scope != pb.PermissionScope_PERMISSION_SCOPE_ALWAYS || !strings.Contains(g.Note, "`touch ../outside.txt` 开头的命令") {
		t.Fatalf("grant %+v", g)
	}
	p := a.Proto()
	if len(p.Scopes) != 2 || p.Scopes[1] != pb.PermissionScope_PERMISSION_SCOPE_ALWAYS || p.Grants[0].AgentLabel != g.Label || !strings.Contains(p.Input, "$ touch ../outside.txt") {
		t.Fatalf("card %+v", p)
	}

	// Answers: allow, always, deny, deny with a reason.
	for _, c := range []struct {
		dec        *pb.PermissionDecision
		keys, then string
	}{
		{&pb.PermissionDecision{Allow: true, Scope: pb.PermissionScope_PERMISSION_SCOPE_ONCE}, "enter", ""},
		{&pb.PermissionDecision{Allow: true, Scope: pb.PermissionScope_PERMISSION_SCOPE_ALWAYS}, "down enter", ""},
		{&pb.PermissionDecision{}, "down down enter", ""},
		{&pb.PermissionDecision{Message: "  use /tmp instead "}, "down down enter", "use /tmp instead"},
	} {
		key, then, err := a.Choose(c.dec)
		if err != nil {
			t.Fatal(err)
		}
		keys, _ := d.KeysFor(key)
		if strings.Join(keys, " ") != c.keys || then != c.then {
			t.Errorf("%v: keys %v then %q", c.dec, keys, then)
		}
	}
	if _, _, err := a.Choose(&pb.PermissionDecision{Allow: true, Scope: pb.PermissionScope_PERMISSION_SCOPE_SESSION}); err == nil {
		t.Error("this dialog offers no session scope")
	}
}

func TestApprovalPatchCard(t *testing.T) {
	d := screenOf(t, "approval_patch").Dialog
	if d == nil || d.Approval == nil {
		t.Fatal("no approval")
	}
	a := d.Approval
	if a.Tool != "apply_patch" || a.Summary != "/home/me/scratch/scratch-codex/note.txt" || a.Reason != "" {
		t.Fatalf("approval %+v", a)
	}
	// The edits shown over the dialog come with it.
	if !strings.HasPrefix(a.Detail, "• Added ~/scratch/scratch-codex/note.txt (+1 -0)\n    1 +hi") || strings.Contains(a.Detail, "Show details") {
		t.Fatalf("detail %q", a.Detail)
	}
	if len(a.Grants) != 1 || a.Grants[0].Scope != pb.PermissionScope_PERMISSION_SCOPE_SESSION || a.Grants[0].Note != "本会话里改这些文件不再问" {
		t.Fatalf("grants %+v", a.Grants)
	}
}

// The older capture (0.165) reads the same way.
func TestApprovalExecCardOlder(t *testing.T) {
	a := screenOf(t, "approval_exec").Dialog.Approval
	if a == nil || a.Summary != "touch /home/me/scratch/scratch-codex/outside-workspace.txt" || a.Once != "1" || a.DenyAndTell != "3" {
		t.Fatalf("approval %+v", a)
	}
}

func TestPlanQuestionCard(t *testing.T) {
	d := screenOf(t, "plan_q1").Dialog
	if d == nil || d.Ask == nil || d.Approval != nil {
		t.Fatalf("no question: %+v", d)
	}
	if d.Header != "Question 1/2" || d.Question != "Which word?" || d.Cursor != 0 || d.Ask.Other != "3" || d.Ask.NotesOpen || d.Ask.Typing {
		t.Fatalf("question %+v ask %+v", d, d.Ask)
	}
	qs := d.Questions().GetQuestions()
	if len(qs) != 1 || len(qs[0].Options) != 2 || qs[0].Options[0].Label != "hi (Recommended)" || qs[0].Options[0].Description != "Use hi." {
		t.Fatalf("card %+v", qs)
	}
	for _, c := range []struct {
		ans        *pb.Answer
		keys, text string
	}{
		{&pb.Answer{Selected: []string{"hello"}}, "down enter", ""},
		{&pb.Answer{Selected: []string{"hi (Recommended)"}, Text: "but shout it"}, "tab", "but shout it"},
		{&pb.Answer{Text: "hey"}, "down down tab", "hey"},
	} {
		keys, text, err := d.AnswerKeys(c.ans)
		if err != nil || strings.Join(keys, " ") != c.keys || text != c.text {
			t.Errorf("%v: keys %v text %q err %v", c.ans, keys, text, err)
		}
	}
	if _, _, err := d.AnswerKeys(&pb.Answer{Selected: []string{"None of the above"}}); err == nil {
		t.Error("the typed-answer option is not a choice")
	}
}

func TestPlanQuestionNotes(t *testing.T) {
	// Notes opened and empty: Tab closes them first.
	d := screenOf(t, "plan_q2_notes").Dialog
	if d == nil || d.Ask == nil || !d.Ask.NotesOpen || d.Cursor != 2 {
		t.Fatalf("notes %+v", d)
	}
	keys, _, err := d.AnswerKeys(&pb.Answer{Selected: []string{"lower (Recommended)"}})
	if err != nil || strings.Join(keys, " ") != "tab up up enter" {
		t.Fatalf("keys %v %v", keys, err)
	}
	// Someone typing on the computer: hands off.
	d = screenOf(t, "plan_q2_typed").Dialog
	if d == nil || d.Ask == nil || !d.Ask.Typing {
		t.Fatalf("typed %+v", d)
	}
	if _, _, err := d.AnswerKeys(&pb.Answer{Selected: []string{"upper"}}); !errors.Is(err, screen.ErrTyping) {
		t.Fatalf("err %v", err)
	}
	// The rev stays the same while notes come and go.
	if d.Rev != screenOf(t, "plan_q2_notes").Dialog.Rev {
		t.Fatal("rev changed with the notes")
	}
}

func TestOtherDialogs(t *testing.T) {
	// "Implement this plan?" stays a dialog, its descriptions apart.
	d := screenOf(t, "plan_implement").Dialog
	if d == nil || d.Approval != nil || d.Ask != nil || d.Question != "Implement this plan?" {
		t.Fatalf("dialog %+v", d)
	}
	if d.Options[0].Label != "Yes, implement this plan" || d.Options[0].Detail != "Switch to Default and start coding" {
		t.Fatalf("options %+v", d.Options)
	}
	// An async question waiting leaves the prompt box free.
	st := screenOf(t, "async_question_waiting")
	if st.Dialog != nil || !st.InputVisible || st.Draft != "" {
		t.Fatalf("waiting: %+v", st)
	}
	// Its editor (⇧← on the computer) is neither a dialog nor the prompt
	// box: the card comes from the transcript, and nothing is typed.
	for _, name := range []string{"async_editor", "async_editor_free"} {
		if st := screenOf(t, name); st.Dialog != nil || st.InputVisible {
			t.Fatalf("%s: %+v", name, st)
		}
	}
}

// A long option wraps under its label; a freeform question has no options.
func TestWrappedOptionAndFreeform(t *testing.T) {
	bg := "\x1b[48;2;65;65;65m"
	// Rows are padded to the width on the shading, as Codex draws them.
	line := func(s string) string { return bg + s + "    \x1b[0m\r\n" }
	wrappedScreen := "› done\r\n\r\n" +
		line("  Would you like to run the following command?") + line("") +
		line("  $ npm run build -- --filter very-long-package-name") + line("") +
		line("› 1. Yes, proceed (y)") +
		line("  2. Yes, and don't ask again for commands that start with `npm run build --") +
		line("     --filter very-long-package-name` (p)") +
		line("  3. No, and tell Codex what to do differently (esc)") + line("") +
		line("  Press enter to confirm or esc to cancel")
	d := ParseScreen(wrappedScreen).Dialog
	if d == nil || len(d.Options) != 3 || d.Approval == nil {
		t.Fatalf("dialog %+v", d)
	}
	if g := d.Approval.Grants; len(g) != 1 || !strings.Contains(g[0].Note, "`npm run build -- --filter very-long-package-name`") {
		t.Fatalf("grants %+v", g)
	}

	freeform := "› plan it\r\n\r\n" +
		line("  \x1b[2mQuestion 2/2 (1 unanswered)") + line("  Share details.") + line("") +
		line("  \x1b[1m›\x1b[0m"+bg+" \x1b[2mType your answer (optional)") + line("") +
		line("  enter to submit all | esc to interrupt")
	d = ParseScreen(freeform).Dialog
	if d == nil || d.Ask == nil || !d.Ask.Freeform || d.Ask.Typing || d.Header != "Question 2/2" || d.Question != "Share details." {
		t.Fatalf("freeform %+v", d)
	}
	keys, text, err := d.AnswerKeys(&pb.Answer{Text: "none"})
	if err != nil || len(keys) != 0 || text != "none" {
		t.Fatalf("keys %v text %q err %v", keys, text, err)
	}
}

// The card is judged on the command alone, not on the reason beside it.
func TestApprovalDestructive(t *testing.T) {
	a := *screenOf(t, "approval_exec_prefix").Dialog.Approval
	if p := a.Proto(); p.Destructive {
		t.Fatalf("touch marked destructive: %v", p)
	}
	a.Summary, a.Command = "git push --force origin main", "git push --force origin main"
	if p := a.Proto(); !p.Destructive || p.DestructiveReason == "" {
		t.Fatalf("force push not destructive: %v", p)
	}
	// Allowed once at most: the "commands that start with" rule is refused.
	if _, _, err := a.Choose(&pb.PermissionDecision{Allow: true, Scope: pb.PermissionScope_PERMISSION_SCOPE_ALWAYS}); err == nil {
		t.Fatal("always allowed on a destructive approval")
	}
	if key, _, err := a.Choose(&pb.PermissionDecision{Allow: true, Scope: pb.PermissionScope_PERMISSION_SCOPE_ONCE}); err != nil || key != "1" {
		t.Fatalf("once: %q %v", key, err)
	}
	a.Summary, a.Command = "ls", "ls"
	a.Reason, a.Detail = "rm -rf would be faster", "$ ls\n\nReason: rm -rf would be faster"
	if p := a.Proto(); p.Destructive {
		t.Fatalf("the reason's words were read as a command: %v", p)
	}
	patch := screen.Approval{Tool: "apply_patch", Summary: "src/a.go", Detail: "• Deleted src/a.go (+0 -3)"}
	if p := patch.Proto(); !p.Destructive {
		t.Fatalf("a patch deleting a file: %v", p)
	}
}
