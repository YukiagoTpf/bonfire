package codex

import (
	"regexp"
	"strings"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/screen"
)

// Codex's approvals and the questions of its Plan mode are dialogs on the
// screen; they become permission and question cards (docs/protocol.md
// §7.3). The words below are Codex's own (0.166, tui/src/bottom_pane:
// approval_overlay.rs, request_user_input).

var (
	// "Question 1/2 (2 unanswered) · auto-resolves in 1m 00s": the count
	// and the countdown change while the question stays the same.
	questionHeaderRe = regexp.MustCompile(`^\s*(Question \d+/\d+)\b`)
	// The editor of async questions: "1 of 2" over the question.
	editorHeaderRe = regexp.MustCompile(`^\s*\d+ of \d+\s*$`)
)

// otherLabel is the option Codex adds for an answer of one's own.
const otherLabel = "None of the above"

// asyncEditor tells the panel of Codex's editor for async questions.
func asyncEditor(body []string) bool {
	for _, t := range body {
		if strings.TrimSpace(t) != "" {
			return editorHeaderRe.MatchString(t)
		}
	}
	return false
}

// readAsk recognizes one question of Codex's question form (Plan mode's
// request_user_input): "Question i/n" over the question, the options, and
// a notes field under them once Tab opened it.
func readAsk(d *screen.Dialog, body []string, below []screen.Line, belowTexts []string) bool {
	at := 0
	for at < len(body) && strings.TrimSpace(body[at]) == "" {
		at++
	}
	if at == len(body) {
		return false
	}
	m := questionHeaderRe.FindStringSubmatch(body[at])
	if m == nil {
		return false
	}
	d.Header, d.Question, d.Detail = m[1], strings.Join(paragraphs(body[at+1:]), "\n\n"), ""
	ask := &screen.Ask{}
	for _, o := range d.Options {
		if o.Label == otherLabel {
			ask.Other = o.Key
		}
	}
	for k, l := range below {
		if shaded(l) && strings.HasPrefix(strings.TrimSpace(belowTexts[k]), "›") {
			ask.Typing = typed(l)
			ask.NotesOpen = !ask.Typing
			break
		}
	}
	d.Ask = ask
	return true
}

// findFreeform finds a question of the form that takes typed words only:
// "Question i/n", the question, and a field ("› Type your answer").
func findFreeform(lines []screen.Line, texts []string, end int) *screen.Dialog {
	hdr := -1
	for i := end; i >= 0 && i >= end-24; i-- {
		if shaded(lines[i]) && questionHeaderRe.MatchString(texts[i]) {
			hdr = i
			break
		}
	}
	if hdr < 0 {
		return nil
	}
	field := -1
	for i := hdr + 1; i <= end; i++ {
		if shaded(lines[i]) && strings.HasPrefix(strings.TrimSpace(texts[i]), "›") {
			field = i
			break
		}
	}
	if field < 0 {
		return nil
	}
	d := &screen.Dialog{Cursor: -1}
	d.Header = questionHeaderRe.FindStringSubmatch(texts[hdr])[1]
	d.Question = strings.Join(paragraphs(texts[hdr+1:field]), "\n\n")
	d.Ask = &screen.Ask{Freeform: true, Typing: typed(lines[field])}
	d.Rev = d.ComputeRev()
	return d
}

// typed tells a field with words in it from one showing its gray
// placeholder.
func typed(l screen.Line) bool {
	seen := false
	for _, sp := range l.Spans {
		text := sp.Text
		if !seen {
			i := strings.Index(text, "›")
			if i < 0 {
				continue
			}
			seen, text = true, text[i+len("›"):]
		}
		if !sp.Dim && strings.TrimSpace(text) != "" {
			return true
		}
	}
	return false
}

// approvalTitles are the questions of Codex's approval dialogs, with the
// name of what each asks for.
var approvalTitles = []struct {
	re   *regexp.Regexp
	tool string
}{
	{regexp.MustCompile(`^Would you like to run the following command\?$`), "exec"},
	{regexp.MustCompile(`^Would you like to send input to (?:the existing terminal|terminal \S+)\?$`), "write_stdin"},
	{regexp.MustCompile(`^Would you like to make the following edits\?$`), "apply_patch"},
	{regexp.MustCompile(`^Do you want to approve network access to "(.+)"\?$`), "network"},
	{regexp.MustCompile(`^Would you like to grant these permissions\?$`), "permissions"},
	{regexp.MustCompile(`^(.+) needs your approval\.$`), "mcp"},
}

var prefixRuleRe = regexp.MustCompile("^Yes, and don't ask again for commands that start with `(.+)`$")

// readApproval recognizes Codex's approval dialogs: the question names
// what is asked for, the lines under it say what and why, and each option
// is one of a few answers. Anything else stays a generic dialog card.
func readApproval(d *screen.Dialog, body []string, edits string) *screen.Approval {
	paras := paragraphs(body)
	if len(paras) == 0 {
		return nil
	}
	a := &screen.Approval{}
	host := ""
	for _, t := range approvalTitles {
		if m := t.re.FindStringSubmatch(paras[0]); m != nil {
			a.Tool = t.tool
			if t.tool == "network" {
				host = m[1]
				a.Summary = host
			}
			break
		}
	}
	if a.Tool == "" {
		return nil
	}
	var dests []string
	for _, p := range paras[1:] {
		line := firstLine(p)
		switch {
		case strings.HasPrefix(line, "Reason: "):
			a.Reason = strings.TrimPrefix(line, "Reason: ")
		case strings.HasPrefix(line, "Description: "):
			if r := strings.TrimPrefix(line, "Description: "); r != "Apply proposed file edits" {
				a.Reason = r
			}
		case strings.HasPrefix(line, "$ "):
			a.Summary = strings.TrimPrefix(line, "$ ")
			a.Command = strings.TrimPrefix(strings.TrimSpace(p), "$ ")
		case strings.HasPrefix(line, "Input: "):
			a.Summary = strings.TrimPrefix(line, "Input: ")
		case strings.HasPrefix(line, "Permission rule: "):
			if a.Summary == "" {
				a.Summary = strings.TrimPrefix(line, "Permission rule: ")
			}
		}
		for _, l := range strings.Split(p, "\n") {
			if dest, ok := strings.CutPrefix(l, "Destination: "); ok {
				dests = append(dests, dest)
			}
		}
	}
	if len(dests) > 0 {
		a.Summary = dests[0]
		if len(dests) > 1 {
			a.Summary += " …"
		}
	}
	if a.Tool == "mcp" && a.Summary == "" && len(paras) > 1 {
		a.Summary = firstLine(paras[len(paras)-1])
	}
	a.Detail = strings.Join(paras[1:], "\n")
	if edits != "" {
		a.Detail = strings.TrimSpace(edits + "\n\n" + a.Detail)
	}
	for _, o := range d.Options {
		classify(a, o, host)
	}
	if a.Once == "" || (a.Deny == "" && a.DenyAndTell == "") {
		return nil
	}
	return a
}

// classify files one option of an approval dialog under its answer.
// Options the card does not offer (deny a host for good, a stricter
// review) are left to the computer.
func classify(a *screen.Approval, o screen.DialogOption, host string) {
	grant := func(scope pb.PermissionScope, note string) {
		a.Grants = append(a.Grants, screen.Grant{Key: o.Key, Scope: scope, Note: note, Label: o.Label})
	}
	if m := prefixRuleRe.FindStringSubmatch(o.Label); m != nil {
		grant(pb.PermissionScope_PERMISSION_SCOPE_ALWAYS, "以 `"+m[1]+"` 开头的命令以后都不再问（Codex 记成规则，以后的会话也算）")
		return
	}
	switch o.Label {
	case "Yes, proceed", "Yes, just this once", "Yes, grant these permissions for this turn", "Yes, provide the requested info":
		a.Once = o.Key
	case "Yes, and allow this host in the future":
		grant(pb.PermissionScope_PERMISSION_SCOPE_ALWAYS, "以后都放行 "+host+"（Codex 记进配置，以后的会话也算）")
	case "Yes, and don't ask again for this command in this session":
		grant(pb.PermissionScope_PERMISSION_SCOPE_SESSION, "本会话里这条命令不再问")
	case "Yes, and allow this host for this conversation":
		grant(pb.PermissionScope_PERMISSION_SCOPE_SESSION, "本会话里都放行 "+host)
	case "Yes, and don't ask again for these files":
		grant(pb.PermissionScope_PERMISSION_SCOPE_SESSION, "本会话里改这些文件不再问")
	case "Yes, and allow these permissions for this session", "Yes, grant these permissions for this session":
		grant(pb.PermissionScope_PERMISSION_SCOPE_SESSION, "本会话里都给这些权限")
	case "No, continue without running it", "No, continue without permissions", "No, but continue without it":
		a.Deny = o.Key
	case "No, and tell Codex what to do differently":
		a.DenyAndTell = o.Key
	}
}

// editsAbove reads the edits Codex shows above its approval for them: the
// last history cell over the panel ("• Added path (+1 -0)" and its diff).
func editsAbove(lines []screen.Line, texts []string, top int) string {
	var out []string
	for i := top - 1; i >= 0 && i >= top-60; i-- {
		// Diff lines are shaded green and red; a prompt echoed in the
		// conversation ends the search.
		t := strings.TrimRight(texts[i], " ")
		if strings.HasPrefix(t, "›") {
			return ""
		}
		if strings.Contains(t, "Show details") || (len(out) == 0 && strings.TrimSpace(t) == "") {
			continue
		}
		if strings.HasPrefix(t, "• ") {
			if !editRe.MatchString(t) {
				return ""
			}
			out = append(out, t)
			break
		}
		out = append(out, t)
	}
	if len(out) == 0 || !editRe.MatchString(out[len(out)-1]) {
		return ""
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return strings.Join(out, "\n")
}

var editRe = regexp.MustCompile(`^• (?:Added|Edited|Deleted|Moved|Renamed) `)
