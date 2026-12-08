package screen

import (
	"errors"
	"fmt"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/danger"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Some dialogs make better cards than the generic one (docs/protocol.md
// §7.3): an agent's approvals become permission cards, and the questions
// of its own question form become question cards. Agent adapters read
// them from their screens; the answers are still keys.

// Approval reads a dialog that asks to allow something: what it asks for,
// and which option gives each answer.
type Approval struct {
	// What is asked for, in the agent's words: "exec", "apply_patch", ...
	Tool string
	// One line: the command, the file, the host.
	Summary string
	// The whole command, all its lines, when the dialog runs one.
	Command string
	// Why the agent asks, if it says.
	Reason string
	// What the dialog shows above its options.
	Detail string
	// Option keys, "" when the dialog does not offer them. Once allows this
	// time; Deny refuses and lets the agent go on; DenyAndTell refuses and
	// stops the turn for the user to say what to do instead.
	Once, Deny, DenyAndTell string
	// Whether the card can collect a reason to send after denying.
	AllowRejectMessage bool
	// Ways to allow beyond this once.
	Grants []Grant
}

// Grant is an option that allows beyond this once.
type Grant struct {
	Key   string
	Scope pb.PermissionScope
	// What it lets through, for the card.
	Note string
	// The option as the agent words it.
	Label string
}

// Proto converts the approval for a permission card.
func (a *Approval) Proto() *pb.PermissionRequest {
	p := &pb.PermissionRequest{
		ToolName: a.Tool, Summary: a.Summary, Input: a.Detail, Reason: a.Reason,
		Scopes:             []pb.PermissionScope{pb.PermissionScope_PERMISSION_SCOPE_ONCE},
		AllowRejectMessage: a.AllowRejectMessage,
	}
	for _, g := range a.Grants {
		p.Scopes = append(p.Scopes, g.Scope)
		p.Grants = append(p.Grants, &pb.PermissionGrant{Scope: g.Scope, Note: g.Note, AgentLabel: g.Label})
	}
	if v := a.verdict(); v.Destructive {
		p.Destructive, p.DestructiveReason = true, v.Line()
	}
	return p
}

// verdict judges the approval on the command alone: the detail also holds
// the agent's reason, whose words are not run. A patch's detail lists its
// files.
func (a *Approval) verdict() danger.Verdict {
	in := a.Command
	if in == "" && !strings.Contains(a.Tool, "exec") && a.Tool != "write_stdin" {
		in = a.Detail
	}
	return danger.Check(a.Tool, "", in, a.Summary)
}

// Choose picks the option for a decision. then is what to send as a
// message once the dialog is gone: the reason for a denial. A denial with
// a reason stops the turn when the dialog offers that, so the reason is
// the next thing the agent reads.
func (a *Approval) Choose(d *pb.PermissionDecision) (key, then string, err error) {
	if d.GetAllow() {
		switch d.GetScope() {
		case pb.PermissionScope_PERMISSION_SCOPE_UNSPECIFIED, pb.PermissionScope_PERMISSION_SCOPE_ONCE:
			if a.Once != "" {
				return a.Once, "", nil
			}
		default:
			// What cannot be undone is allowed once at most.
			if a.verdict().Destructive {
				return "", "", errors.New(danger.OnlyOnce)
			}
			for _, g := range a.Grants {
				if g.Scope == d.GetScope() {
					return g.Key, "", nil
				}
			}
		}
		return "", "", fmt.Errorf("the dialog does not offer to allow %s", strings.ToLower(strings.TrimPrefix(d.GetScope().String(), "PERMISSION_SCOPE_")))
	}
	reason := strings.TrimSpace(d.GetMessage())
	switch {
	case reason != "" && a.DenyAndTell != "":
		return a.DenyAndTell, reason, nil
	case a.Deny != "":
		return a.Deny, reason, nil
	case a.DenyAndTell != "":
		return a.DenyAndTell, reason, nil
	}
	return "", "", errors.New("the dialog offers no way to deny")
}

// Ask reads one question of an agent's own question form (Codex's
// Plan-mode questions). The dialog's question and options are the
// question's.
type Ask struct {
	// Key of the option whose answer is typed ("None of the above"); ""
	// if none. The card leaves it out: its own answer goes there.
	Other string
	// The question takes typed words only.
	Freeform bool
	// The notes field under the options is open and empty: Tab closes it
	// before the cursor moves.
	NotesOpen bool
	// Someone is typing an answer on the computer.
	Typing bool
}

// ErrTyping: someone is typing into the dialog on the computer; keys from
// afar would mix with their words.
var ErrTyping = errors.New("someone is typing an answer on the computer")

// Questions converts a dialog with an Ask, or a step of a Form, for a
// question card. The option for typed words is left out: the card takes
// words of its own.
func (d *Dialog) Questions() *pb.Questions {
	q := &pb.Question{Header: d.Header, Question: d.Question}
	if d.Form != nil {
		q.MultiSelect = d.Form.Multi
	}
	for _, o := range d.Options {
		if d.Ask != nil && o.Key == d.Ask.Other || d.Form != nil && o.Kind == "type_something" {
			continue
		}
		q.Options = append(q.Options, &pb.QuestionOption{Label: o.Label, Description: o.Detail})
	}
	return &pb.Questions{Questions: []*pb.Question{q}}
}

// AnswerKeys turns the answer to an Ask into keys to press, then words to
// type and Enter ("" types nothing). An option with words of its own takes
// them as its note.
func (d *Dialog) AnswerKeys(a *pb.Answer) (keys []string, text string, err error) {
	ask := d.Ask
	if ask == nil {
		return nil, "", errors.New("not a question")
	}
	if ask.Typing {
		return nil, "", ErrTyping
	}
	text = strings.TrimSpace(a.GetText())
	if ask.Freeform {
		if text == "" {
			return nil, "", errors.New("the question needs typed words")
		}
		return nil, text, nil
	}
	key := ""
	if sel := a.GetSelected(); len(sel) > 0 {
		for _, o := range d.Options {
			if o.Label == sel[0] && o.Key != ask.Other {
				key = o.Key
			}
		}
		if key == "" {
			return nil, "", fmt.Errorf("no option %q", sel[0])
		}
	} else if text != "" {
		if ask.Other == "" {
			return nil, "", errors.New("the question takes one of its options; words go with an option")
		}
		key = ask.Other
	} else {
		return nil, "", errors.New("empty answer")
	}
	if ask.NotesOpen {
		keys = append(keys, "tab")
	}
	move, err := d.MoveTo(key)
	if err != nil {
		return nil, "", err
	}
	keys = append(keys, move...)
	if text == "" {
		return append(keys, "enter"), "", nil
	}
	// Tab opens the option's notes.
	return append(keys, "tab"), text, nil
}
