package agy

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/danger"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/screen"
)

const (
	commandQuestion = "Run this command?"
	commandSubject  = "Requesting permission for:"
	commandFooter   = "↑/↓ Navigate · tab Amend · ctrl+g edit/expand command"
	fileFooter      = "↑/↓ Navigate · f full diff"
	fileAutoApprove = "shift+tab to auto-approve file edits"
	sessionPrefix   = "Yes, and always allow in this conversation for commands that start with "
	alwaysPrefix    = "Yes, and always allow for commands that start with "
	alwaysSuffix    = " (Persist to settings.json)"
)

var fileSummary = regexp.MustCompile(`^(.+?)\s+(\+[0-9]+(?:\s+-[0-9]+)?|-[0-9]+)$`)

func permissionDialog(title string, body []string, width int) *screen.Dialog {
	var question, once, deny, tool, footer string
	switch title {
	case "Command":
		question, once, deny, tool, footer = commandQuestion, "Yes, run command", "No, cancel", "run_command", commandFooter
	case "Create file":
		question, once, deny, tool, footer = "Allow creation of this file?", "Yes, allow creation", "No, deny creation", "write_to_file", fileFooter
	case "Pending edit":
		question, once, deny, tool, footer = "Accept this file edit?", "Yes, accept this change", "No, reject this change", "replace_file_content", fileFooter
	default:
		return nil
	}
	lines := nonempty(body)
	// A command amendment changes the options and uses an editor footer.
	// Leave the keyboard with the terminal while that editor is open.
	footerAt := len(lines) - 1
	for footerAt >= 0 && !strings.HasPrefix(lines[footerAt], "↑/↓ Navigate") {
		footerAt--
	}
	if footerAt < 0 || !screen.SameWords(strings.Join(lines[footerAt:], " "), footer) {
		return nil
	}
	q := footerAt - 1
	for q >= 0 && lines[q] != question {
		q--
	}
	if q < 1 {
		return nil
	}
	cursor := -1
	var rows []optionRow
	for _, l := range lines[q+1 : footerAt] {
		if !appendOption(&rows, &cursor, l, 4, false) {
			return nil
		}
	}
	if cursor < 0 || len(rows) < 2 || rows[0].label != once || rows[len(rows)-1].label != deny {
		return nil
	}
	a := &screen.Approval{Tool: tool, Once: "1", Deny: strconv.Itoa(len(rows))}
	if title == "Command" {
		if !commandApproval(a, lines[:q], rows[1:len(rows)-1], width) {
			return nil
		}
		a.AllowRejectMessage = true
	} else {
		if len(rows) != 2 {
			return nil
		}
		fileRows := lines[:q]
		if fileRows[len(fileRows)-1] == fileAutoApprove {
			fileRows = fileRows[:len(fileRows)-1]
		}
		if len(fileRows) == 0 || !fileApproval(a, fileRows) {
			return nil
		}
	}
	d := &screen.Dialog{Header: title, Question: question, Detail: a.Detail, Approval: a, Cursor: cursor, Numbered: true}
	for i, r := range rows {
		d.Options = append(d.Options, screen.DialogOption{Key: strconv.Itoa(i + 1), Label: r.label})
	}
	// The subject must be part of the revision: two files, or two simple
	// command prompts, can have exactly the same option labels.
	revision := *d
	revision.Question += "\n" + a.Detail
	d.Rev = revision.ComputeRev()
	return d
}

func commandApproval(a *screen.Approval, subject []string, grants []optionRow, ruleWidth int) bool {
	if len(subject) < 2 || subject[0] != commandSubject || len(grants) != 0 && len(grants) != 2 {
		return false
	}
	shown := strings.Join(subject[1:], "\n")
	command := shown
	if len(subject) > 2 {
		// Agy wraps commands inside the panel, nine columns short of
		// the rule. An overlong word can run one column past that limit.
		command = screen.Unwrap(subject[1:], ruleWidth-9)
	}
	if len(grants) == 2 {
		session, ok := grantPrefix(grants[0].label, sessionPrefix, "")
		always, okAlways := grantPrefix(grants[1].label, alwaysPrefix, alwaysSuffix)
		if ok && okAlways && session == always && !strings.Contains(session, "…") && !strings.Contains(session, "...") {
			a.Grants = []screen.Grant{
				{Key: "2", Scope: pb.PermissionScope_PERMISSION_SCOPE_SESSION, Note: session, Label: grants[0].label},
				{Key: "3", Scope: pb.PermissionScope_PERMISSION_SCOPE_ALWAYS, Note: always, Label: grants[1].label},
			}
		}
	}
	if strings.ContainsAny(shown, "…\x00") || strings.Contains(shown, "...") || !validLabel(command) {
		return false
	}
	a.Summary, a.Command, a.Detail = strings.ReplaceAll(command, "\n", " "), command, shown
	if shown != command && danger.Command(shown).Destructive {
		// Treat a destructive line as such even when the terminal view
		// cannot distinguish a soft wrap from a shell line break.
		a.Command = shown
	}
	return true
}

func grantPrefix(label, before, after string) (string, bool) {
	text, prefix := strings.CutPrefix(label, before+"'")
	text, suffix := strings.CutSuffix(text, "'"+after)
	return text, prefix && suffix && text != ""
}

func fileApproval(a *screen.Approval, lines []string) bool {
	for i, line := range lines {
		if m := fileSummary.FindStringSubmatch(line); m != nil && m[1] != "" {
			path := strings.Join(lines[:i], "") + m[1]
			if !validLabel(path) || strings.Contains(path, "…") || strings.Contains(path, "...") {
				return false
			}
			a.Summary = path + " " + m[2]
			a.Detail = strings.Join(lines, "\n")
			// Approval's danger check accepts the native structured file
			// input. Keep the visible diff in Detail for the card.
			input, _ := json.Marshal(map[string]string{"path": path})
			a.Command = string(input)
			return true
		}
	}
	return false
}
