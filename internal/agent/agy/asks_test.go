package agy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/screen"
)

const questionCall = `{"name":"ask_question","args":{"questions":[{"question":"Pick a color","is_multi_select":false,"options":["Red","Green"]}]}}`

func formAdapter(t *testing.T) agent.QuestionForms {
	t.Helper()
	a, ok := any(&Adapter{}).(agent.QuestionForms)
	if !ok {
		t.Fatal("agy does not implement agent.QuestionForms")
	}
	return a
}

func TestWatchQuestionForm(t *testing.T) {
	a := formAdapter(t)
	path := filepath.Join(t.TempDir(), "transcript_full.jsonl")
	user := `{"type":"USER_INPUT"}` + "\n"
	planner := `{"type":"PLANNER_RESPONSE","tool_calls":[{"name":"run_command"},` + questionCall + `]}`
	result := `{"type":"GENERIC","status":"DONE","content":"A1: Green"}` + "\n"
	write := func(data string, flag int) {
		t.Helper()
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|flag, 0600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.WriteString(data); err != nil {
			t.Fatal(err)
		}
	}
	w := a.WatchForms(path)
	check := func(id string) {
		t.Helper()
		c, err := w.Waiting()
		if err != nil || (c == nil) != (id == "") {
			t.Fatalf("Waiting = %v, %v, want %q", c, err, id)
		}
		if c != nil {
			q := c.Questions.GetQuestions()[0]
			if c.ID != id || q.GetQuestion() != "Pick a color" || q.GetHeader() != "" || !q.GetAllowCustom() || q.GetMultiSelect() || q.GetOptions()[1].GetLabel() != "Green" {
				t.Fatalf("Waiting = %+v", c)
			}
		}
	}
	write(user+planner, os.O_TRUNC)
	check("")
	write("\n", os.O_APPEND)
	check(toolCallID(int64(len(user)), 1))
	write(result, os.O_APPEND)
	check(toolCallID(int64(len(user)), 1))
	write(result, os.O_APPEND)
	check("")
	write(planner+"\n", os.O_TRUNC)
	check(toolCallID(0, 1))
	write(user, os.O_APPEND)
	check("")
	write(planner+"\n", os.O_APPEND)
	check(toolCallID(int64(len(planner)+1+len(user)), 1))
	write(`{"type":"PLANNER_RESPONSE"}`+"\n", os.O_APPEND)
	check("")
	write(planner+"\n{bad JSON}\n", os.O_TRUNC)
	check("")
	write(planner+"\n", os.O_TRUNC)
	check(toolCallID(0, 1))
	replacement := path + ".replacement"
	if err := os.WriteFile(replacement, []byte(user+result+result+result), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, path); err != nil {
		t.Fatal(err)
	}
	check("")
}

func TestWatchQuestionFormStopsAtResultOrLimit(t *testing.T) {
	a := formAdapter(t)
	planner := `{"type":"PLANNER_RESPONSE","tool_calls":[` + questionCall + `]}` + "\n"
	for _, tt := range []struct{ name, tail string }{
		{"answer", `{"type":"GENERIC","status":"DONE","content":"A1: Green"}` + "\n"},
		{"write in", `{"type":"GENERIC","status":"DONE","content":"A1: Green, plus a note"}` + "\n"},
		{"skip", `{"type":"GENERIC","status":"DONE","content":"A1: User Skipped"}` + "\n"},
		{"denied", `{"type":"GENERIC","status":"ERROR"}` + "\n"},
		{"oversized partial record", `{"type":"GENERIC","content":"` + strings.Repeat("x", 2<<20)},
		{"tail moved past waiting call", strings.Repeat("x", 5<<20)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "transcript.jsonl")
			if err := os.WriteFile(path, []byte(planner), 0600); err != nil {
				t.Fatal(err)
			}
			w := a.WatchForms(path)
			if c, err := w.Waiting(); err != nil || c == nil {
				t.Fatalf("want a waiting form, got %v, %v", c, err)
			}
			if err := os.WriteFile(path, []byte(planner+tt.tail), 0600); err != nil {
				t.Fatal(err)
			}
			if c, err := w.Waiting(); err != nil || c != nil {
				t.Fatalf("want no waiting form, got %v, %v", c, err)
			}
		})
	}
}

const (
	formFooter    = "↑/↓ Navigate · enter Select · esc Skip"
	lastFooter    = "↑/↓ Navigate · ← Back · enter Submit All · esc Skip"
	multiFooter   = "↑/↓ Navigate · ← Back · → Next · space Toggle · enter Submit · esc Skip"
	writeInFooter = "enter Submit · esc Back"
	statusFooter  = "󰝰 project  󱙺 Gemini · tool_use\n"
	rule          = "────────────────────\n"
)

func questionScreen(step, total int, question, options, footer string) string {
	return fmt.Sprintf("Question\n%s\nQuestion %d/%d: %s\n\n%s\n\n%s\n%s", rule, step, total, question, options, footer, statusFooter)
}

func TestAgyQuestionScreen(t *testing.T) {
	screenFor := func(rows string) *screen.Dialog {
		t.Helper()
		s := ParseScreen(questionScreen(2, 3, "Pick fruits with\n  some more text", rows, multiFooter))
		if s.InputVisible || s.Dialog == nil || s.Dialog.Form == nil {
			t.Fatalf("screen = %+v", s)
		}
		return s.Dialog
	}
	d := screenFor("> 1. [x] Long\n       apple option\n  2. [ ] Banana\n  3. Write-in...")
	if d.Form.Step != 1 || len(d.Form.Headers) != 3 || !d.Form.Multi || d.Question != "Pick fruits with some more text" || d.Cursor != 0 || d.Options[0].Label != "Long apple option" || d.Options[0].Check != "on" || d.Options[2].Kind != "type_something" {
		t.Fatalf("form = %+v, dialog = %+v", d.Form, d)
	}
	other := screenFor("  1. [ ] Long\n       apple option\n> 2. [ ] Banana\n  3. Write-in...")
	if other.Rev != d.Rev {
		t.Fatal("cursor and checkmarks changed the revision")
	}
	clipped := questionScreen(2, 4, "Pick fruits", "> 1. [ ] Apple\n  2. [ ] Cherry\n  3. Write-in...", "↑/↓ Navigate · ← Back · → Next · space Toggle · enter")
	clipped = strings.Replace(clipped, rule, strings.Repeat("─", 56)+"\n", 1)
	if d := ParseScreen(clipped).Dialog; d == nil || d.Form == nil || !d.Form.Multi || d.Form.Step != 1 || len(d.Form.Headers) != 4 {
		t.Fatalf("clipped footer dialog = %+v", d)
	}
	lastWriteIn := questionScreen(4, 4, "Pick a month", "  1. June\n> 2. Write-in...\n\nYour answer:\nJuly, when ready", "enter Submit All · esc Back")
	if s := ParseScreen(lastWriteIn); s.Dialog == nil || s.Dialog.Form == nil || s.InputVisible {
		t.Fatalf("last editor screen = %+v", s)
	}
}

func TestAgyPermissionScreen(t *testing.T) {
	permission := func(title, body string) string { return title + "\n" + rule + "\n" + body + "\n" + statusFooter }
	command := func(subject, cursor string) string {
		return permission("Command", "Requesting permission for:\n   "+subject+"\n\nRun this command?\n"+cursor+`1. Yes, run command
  2. Yes, and always allow in this conversation for commands that start with 'printf'
  3. Yes, and always allow for commands that start with 'printf' (Persist to settings.json)
  4. No, cancel

  ↑/↓ Navigate · tab Amend · ctrl+g edit/expand command`)
	}
	cmd := command("printf hello", "> ")
	s := ParseScreen(cmd)
	if s.Dialog == nil || s.Dialog.Approval == nil || s.InputVisible {
		t.Fatalf("screen = %+v", s)
	}
	a := s.Dialog.Approval
	if !a.Proto().GetAllowRejectMessage() {
		t.Fatal("command permission card must let the user deny with a reason")
	}
	if a.Summary != "printf hello" || a.Command != a.Summary || a.Once != "1" || a.Deny != "4" || len(a.Grants) != 2 || a.Grants[0].Note != "printf" || a.Grants[0].Scope != pb.PermissionScope_PERMISSION_SCOPE_SESSION || a.Grants[1].Scope != pb.PermissionScope_PERMISSION_SCOPE_ALWAYS {
		t.Fatalf("approval = %+v", a)
	}
	if k, then, err := a.Choose(&pb.PermissionDecision{Message: "Please skip it"}); k != "4" || then != "Please skip it" || err != nil {
		t.Fatalf("denial = %q, %q, %v", k, then, err)
	}
	if o := ParseScreen(command("printf bye", "> ")).Dialog; o == nil || o.Rev == s.Dialog.Rev {
		t.Fatal("changed command must change revision")
	}
	const token = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWX"
	wrapped := strings.Replace(command("printf\n"+token+"\nYZ0123456789", "> "), rule, strings.Repeat("─", 56)+"\n", 1)
	wrapped = strings.Replace(wrapped, "conversation for commands", "conversation for\ncommands", 1)
	wrapped = strings.Replace(wrapped, "start with 'printf' (Persist", "start with\n'printf' (Persist", 1)
	if d := ParseScreen(wrapped).Dialog; d == nil || d.Approval == nil || d.Approval.Summary != "printf "+token+"YZ0123456789" || len(d.Approval.Grants) != 2 {
		t.Fatalf("wrapped dialog = %+v", d)
	}
	for _, tt := range []struct{ name, ansi string }{
		{"no cursor", command("printf hello", "  ")},
		{"missing command", command("", "> ")},
		{"clipped command", command("printf …", "> ")},
		{"amend empty", strings.ReplaceAll(strings.Replace(cmd, "  4. No, cancel", "> 4. No, and tell Antigravity CLI what to do differently\n    >", 1), "↑/↓ Navigate · tab Amend · ctrl+g edit/expand command", "enter Submit")},
		{"amend typed", strings.ReplaceAll(strings.Replace(cmd, "  4. No, cancel", "> 4. No, and tell Antigravity CLI what to do differently\n    > local reason", 1), "↑/↓ Navigate · tab Amend · ctrl+g edit/expand command", "enter Submit")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if s := ParseScreen(tt.ansi); s.Dialog != nil || s.InputVisible {
				t.Fatalf("unconfirmed screen offers keyboard access: %+v", s)
			}
		})
	}
	for _, tt := range []struct{ title, rows string }{
		{"Create file", "Allow creation of this file?\n> 1. Yes, allow creation\n  2. No, deny creation"},
		{"Pending edit", "shift+tab to auto-approve file edits\nAccept this file edit?\n> 1. Yes, accept this change\n  2. No, reject this change"},
	} {
		t.Run(tt.title, func(t *testing.T) {
			d := ParseScreen(permission(tt.title, "/etc/example.conf  +1\n  1  +  key=value\n\n"+tt.rows+"\n\n  ↑/↓ Navigate · f full diff")).Dialog
			if d == nil || d.Approval == nil || d.Approval.Once != "1" || d.Approval.Deny != "2" || !d.Approval.Proto().GetDestructive() || !strings.Contains(d.Approval.Detail, "key=value") {
				t.Fatalf("file dialog = %+v", d)
			}
		})
	}
}

type replayForm struct {
	t         *testing.T
	frames    []string
	want      []string
	afterLast []string
	transient map[int]string
	index     int
	reads     int
}

func TestDenyAgyCommandWithReason(t *testing.T) {
	a := &Adapter{}
	read := func(name string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join("testdata", "ask", name+".ansi"))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	const reason = "skip the command, just create note.md"
	base, empty, filled := read("perm-cmd"), read("perm-cmd-no-amend"), read("perm-cmd-no-typed")
	initial := ParseScreen(base).Dialog
	if initial == nil || initial.Approval == nil {
		t.Fatal("missing command approval in fixture")
	}
	unselected := strings.Replace(base, "> 1. Yes, run command", "  1. Yes, run command", 1)
	moved := strings.Replace(unselected, "  4. No, cancel", "> 4. No, cancel", 1)
	start := []string{base, strings.Replace(unselected, "  2. Yes,", "> 2. Yes,", 1), strings.Replace(unselected, "  3. Yes,", "> 3. Yes,", 1), moved}
	keys := []string{"down", "down", "down", "tab"}
	afterSubmit := read("after-submit")
	t.Run("submit the reason in the denial editor", func(t *testing.T) {
		d := &replayForm{t: t, frames: append(slices.Clone(start), empty, filled, afterSubmit), want: append(slices.Clone(keys), "type:"+reason, "enter")}
		if next, err := a.DenyWithReason(t.Context(), d, initial, reason); err != nil || next != "" || d.index != len(d.want) || d.reads == 0 {
			t.Fatalf("deny = %q, %v, actions = %d, reads after Enter = %d", next, err, d.index, d.reads)
		}
	})
	t.Run("amend editor does not open", func(t *testing.T) {
		d := &replayForm{t: t, frames: append(slices.Clone(start), moved, afterSubmit), want: append(slices.Clone(keys), "enter")}
		if next, err := a.DenyWithReason(t.Context(), d, initial, reason); err != nil || next != reason || d.index != len(d.want) || d.reads == 0 {
			t.Fatalf("fallback = %q, %v, actions = %d, reads after Enter = %d", next, err, d.index, d.reads)
		}
	})
	t.Run("keep local text", func(t *testing.T) {
		d := &replayForm{t: t, frames: append(slices.Clone(start), filled), want: keys}
		if next, err := a.DenyWithReason(t.Context(), d, initial, reason); !errors.Is(err, screen.ErrTyping) || next != "" {
			t.Fatalf("deny = %q, %v, want ErrTyping", next, err)
		}
	})
	t.Run("editor disappears after paste", func(t *testing.T) {
		d := &replayForm{t: t, frames: append(slices.Clone(start), empty, moved), want: append(slices.Clone(keys), "type:"+reason)}
		if next, err := a.DenyWithReason(t.Context(), d, initial, reason); !errors.Is(err, agent.ErrNotConfirmed) || next != "" {
			t.Fatalf("deny = %q, %v, want ErrNotConfirmed without fallback", next, err)
		}
	})
}

func (d *replayForm) Screen(context.Context) (string, error) {
	d.reads++
	if frame := d.transient[d.index]; d.reads == 1 && frame != "" {
		return frame, nil
	}
	if d.index == len(d.want) && d.reads <= len(d.afterLast) {
		return d.afterLast[d.reads-1], nil
	}
	return d.frames[d.index], nil
}

func (d *replayForm) Command(context.Context, string) error {
	d.t.Fatal("unexpected command")
	return nil
}
func (d *replayForm) Type(_ context.Context, text string) error { return d.press("type:" + text) }
func (d *replayForm) Keys(_ context.Context, keys ...string) error {
	if len(keys) != 1 || slices.Contains(keys, "esc") {
		d.t.Fatalf("unsafe keys: %v", keys)
	}
	return d.press(keys[0])
}

func (d *replayForm) press(key string) error {
	d.t.Helper()
	if d.reads == 0 || d.index >= len(d.want) || d.want[d.index] != key {
		d.t.Fatalf("unexpected %q after %d actions and %d reads, expected %v", key, d.index, d.reads, d.want)
	}
	d.index++
	d.reads = 0
	return nil
}

func TestAnswerAgyForm(t *testing.T) {
	a := formAdapter(t)
	q1 := func(rows string) string { return questionScreen(1, 3, "Pick a color", rows, formFooter) }
	q2 := func(rows, footer string) string { return questionScreen(2, 3, "Pick fruits", rows, footer) }
	q3 := func(rows string) string { return questionScreen(3, 3, "Pick a size", rows, lastFooter) }
	const color = "> 1. Red\n  2. Green\n  3. Write-in..."
	const fruits = "> 1. [ ] Apple\n  2. [x] Cherry\n  3. Write-in..."
	const writeIn = "  1. [x] Apple\n  2. [ ] Cherry\n> 3. Write-in..."
	const size = "> 1. Small\n  2. Large\n  3. Write-in..."
	q := func(question string, multi bool, labels ...string) *pb.Question {
		p := &pb.Question{Question: question, MultiSelect: multi, AllowCustom: true}
		for _, label := range labels {
			p.Options = append(p.Options, &pb.QuestionOption{Label: label})
		}
		return p
	}
	qs := &pb.Questions{Questions: []*pb.Question{q("Pick a color", false, "Red", "Green"), q("Pick fruits", true, "Apple", "Cherry"), q("Pick a size", false, "Small", "Large")}}
	answers := []*pb.Answer{{Question: "Pick a color", Selected: []string{"Green"}}, {Question: "Pick fruits", Selected: []string{"Apple"}, Text: "also mango"}, {Question: "Pick a size", Selected: []string{"Small"}}}
	working := rule + "\x1b[38;2;138;180;248m>\x1b[0m\n" + rule + statusFooter
	t.Run("single, toggle on and off, write in, submit all", func(t *testing.T) {
		d := &replayForm{t: t, frames: []string{
			q1(color), q1("  1. Red\n> 2. Green\n  3. Write-in..."), q2(fruits, multiFooter),
			q2("> 1. [x] Apple\n  2. [x] Cherry\n  3. Write-in...", multiFooter),
			q2("  1. [x] Apple\n> 2. [x] Cherry\n  3. Write-in...", multiFooter),
			q2("  1. [x] Apple\n> 2. [ ] Cherry\n  3. Write-in...", multiFooter),
			q2(writeIn, strings.Replace(multiFooter, "enter Submit", "enter Write-in", 1)),
			q2(writeIn+"\n\n  Your answer:\n", writeInFooter), q2(writeIn+"\n\n  Your answer:\n  also mango", writeInFooter),
			q3(size), working,
		}, want: []string{"down", "enter", "space", "down", "space", "down", "enter", "type:also mango", "enter", "enter"},
			afterLast: []string{q3("> 1. ✓ Small\n  2. Large\n  3. Write-in...")}}
		if err := a.AnswerForm(context.Background(), d, qs, answers); err != nil || d.index != len(d.want) || d.reads < 3 {
			t.Fatalf("answer = %v, actions = %d, final reads = %d", err, d.index, d.reads)
		}
	})
	for _, tt := range []struct {
		name, frame string
		want        error
	}{
		{"already answered differently", q1("> 1. ✓ Red\n  2. Green\n  3. Write-in..."), agent.ErrNotConfirmed},
		{"someone typing", q2(writeIn+"\n\n  Your answer:\n  local draft", writeInFooter), screen.ErrTyping},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d := &replayForm{t: t, frames: []string{tt.frame}}
			if err := a.AnswerForm(context.Background(), d, qs, answers); !errors.Is(err, tt.want) {
				t.Fatalf("error = %v, want %v", err, tt.want)
			}
		})
	}
	t.Run("unchanged screen", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*agent.ScreenWait+time.Second)
		defer cancel()
		d := &replayForm{t: t, frames: []string{q1(color), q1(color)}, want: []string{"down"}}
		if err := a.AnswerForm(ctx, d, qs, answers); !errors.Is(err, agent.ErrNotConfirmed) {
			t.Fatalf("error = %v, want ErrNotConfirmed", err)
		}
	})
	t.Run("screen-only question", func(t *testing.T) {
		first := q1(color)
		p := ParseScreen(first).Dialog.Questions()
		d := &replayForm{t: t, frames: []string{first, q2(fruits, multiFooter)}, want: []string{"enter"}}
		if err := a.AnswerForm(context.Background(), d, p, []*pb.Answer{{Question: "Pick a color", Selected: []string{"Red"}}}); err != nil || d.index != len(d.want) {
			t.Fatalf("answer = %v, keys = %d", err, d.index)
		}
	})
	t.Run("single question with pick and text", func(t *testing.T) {
		one := func(rows, footer string) string { return questionScreen(1, 1, "Pick a color", rows, footer) }
		const custom = "  1. Red\n  2. Green\n> 3. Write-in..."
		initial := one("  1. Red\n> 2. Green\n  3. Write-in...", formFooter)
		d := &replayForm{t: t, frames: []string{
			initial, one(custom, formFooter), one(custom+"\n\nYour answer:", writeInFooter),
			one(custom+"\n\nYour answer:\nGreen, also blue", writeInFooter), working,
		}, want: []string{"down", "enter", "type:Green, also blue", "enter"},
			transient: map[int]string{3: one(custom+"\n\nYour answer:\nGreen, also", writeInFooter)}}
		p := ParseScreen(initial).Dialog.Questions()
		if err := a.AnswerForm(context.Background(), d, p, []*pb.Answer{{Question: "Pick a color", Selected: []string{"Green"}, Text: "also blue"}}); err != nil || d.index != len(d.want) {
			t.Fatalf("answer = %v, actions = %d", err, d.index)
		}
	})
}
