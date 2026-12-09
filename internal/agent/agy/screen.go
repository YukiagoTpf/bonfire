package agy

import (
	"regexp"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/screen"
)

const (
	maxScreenBytes = 256 << 10
	maxScreenRows  = 256
	maxStatusRows  = 3
	trustHint      = "↑/↓ Navigate · enter Confirm"
)

var (
	selectionRow = regexp.MustCompile(`^(?:[>›❯](?:\s|$)|[0-9]+[.)](?:\s|$)|\[[ xX]\](?:\s|$))`)
	menuHint     = regexp.MustCompile(`(?i)(?:^keyboard:|^navigate$|^↑/↓\s+navigate\b|\benter\s+(?:select|confirm|submit)\b|\besc\s+(?:(?:go\s+)?back|skip)\b)`)
	initializing = regexp.MustCompile(`(?i)\binitializing\b`)
)

// ParseScreen recognizes Agy dialogs and the terminal editor.
// Unknown overlays leave the editor unavailable.
func ParseScreen(ansi string) *screen.State {
	st, _, _ := parseScreen(ansi)
	return st
}

// emptyPrompt is confirmation for form submission only. Some herdr
// snapshots omit the editor's foreground color, so the ordinary input
// gate still requires its original ANSI signature.
func parseScreen(ansi string) (st *screen.State, form *questionForm, emptyPrompt bool) {
	st = &screen.State{}
	rows, lines := screenTail(ansi)
	statusStart := firstStatusStart(lines)
	for end := len(lines); end > 0 && end >= statusStart; end-- {
		if lines[end-1] == trustHint {
			st.Dialog = trustDialog(lines[:end])
			if st.Dialog != nil {
				return st, nil, false
			}
		}
	}

	frame := lastRule(lines)
	if frame < 1 {
		return st, nil, false
	}
	switch title := lines[frame-1]; title {
	case "Question", "Command", "Create file", "Pending edit":
		st.Dialog, form = parsePanel(title, lines[frame+1:], screen.Width(lines[frame]))
		return st, form, false
	}
	if frame+1 < statusStart {
		return st, nil, false
	}
	footer := lines[frame+1:]
	for _, line := range footer {
		if initializing.MatchString(line) {
			return st, nil, false
		}
	}

	// Agy draws one row between the rules on an empty editor. If more
	// rows are present, input may be wrapped or a picker may be open.
	if frame < 2 || !screen.IsRule(lines[frame-2]) {
		return st, nil, false
	}
	row := rows[frame-1]
	raw := row.Text()
	emptyPrompt = raw == ">"
	if len(row.Spans) == 0 || row.Spans[0].Bold {
		return st, nil, emptyPrompt
	}
	fg := row.Spans[0].FG
	if fg != "38;2;138;180;248" && fg != "38;5;12" {
		return st, nil, emptyPrompt
	}
	if raw != ">" && !strings.HasPrefix(raw, "> ") {
		return st, nil, false
	}
	st.InputVisible = true
	st.Draft = strings.TrimSpace(raw[1:])
	if len(row.Spans) > 1 {
		hint := row.Spans[len(row.Spans)-1]
		if hint.FG == "38;2;154;160;166" && strings.TrimSpace(hint.Text) == st.Draft &&
			strings.HasSuffix(st.Draft, " (shift+tab to cycle)") {
			st.Draft = ""
		}
	}
	if st.Draft != "" {
		st.DraftLines = 1
	}
	st.PermissionMode = statusPermissionMode(footer)
	return st, nil, emptyPrompt
}

func screenTail(ansi string) ([]screen.Line, []string) {
	if len(ansi) > maxScreenBytes {
		return nil, nil
	}
	rows := screen.Parse(ansi)
	// Parse SGR from the beginning because the style can carry across rows.
	rows = rows[max(0, len(rows)-maxScreenRows):]
	lines := make([]string, len(rows))
	for i, row := range rows {
		lines[i] = strings.TrimSpace(row.Text())
	}
	end := len(lines)
	for end > 0 && lines[end-1] == "" {
		end--
	}
	return rows[:end], lines[:end]
}

// firstStatusStart is the earliest boundary for a trailing status line.
// Keep menu and picker controls in the body, even on short overlays.
func firstStatusStart(lines []string) int {
	start := len(lines)
	for start > max(0, len(lines)-maxStatusRows) {
		line := lines[start-1]
		if screen.IsRule(line) || selectionRow.MatchString(line) || menuHint.MatchString(line) {
			break
		}
		start--
	}
	return start
}

func statusPermissionMode(footer []string) string {
	for _, line := range footer {
		_, mode, ok := strings.Cut(line, "󰒓 ")
		if !ok {
			continue
		}
		name, _, _ := strings.Cut(strings.TrimSpace(mode), " ")
		switch name {
		case "auto", "plan", "accept-edits":
			return name
		}
	}
	return ""
}

// A resumed editor has its own rule below any panel left in scrollback.
func lastRule(lines []string) int {
	for i := len(lines) - 1; i >= 0; i-- {
		if screen.IsRule(lines[i]) {
			return i
		}
	}
	return -1
}

func parsePanel(title string, body []string, width int) (*screen.Dialog, *questionForm) {
	start := firstStatusStart(body)
	for end := start; end <= len(body); end++ {
		if title == "Question" {
			if f := parseQuestionForm(body[:end], width); f != nil {
				return f.dialog(), f
			}
		} else if d := permissionDialog(title, body[:end], width); d != nil {
			return d, nil
		}
	}
	return nil, nil
}

func trustDialog(lines []string) *screen.Dialog {
	var tail []string
	for i := len(lines) - 1; i >= 0 && len(tail) < 7; i-- {
		if lines[i] != "" {
			tail = append(tail, lines[i])
		}
	}
	const question = "Do you trust the contents of this project?"
	const detail = "Antigravity CLI requires permission to read, edit, and execute files here."
	if len(tail) != 7 || tail[3] != detail || tail[4] != question || tail[6] != "Accessing workspace:" {
		return nil
	}
	yes, yesSelected := strings.CutPrefix(tail[2], "> ")
	no, noSelected := strings.CutPrefix(tail[1], "> ")
	if yes != "Yes, I trust this folder" || no != "No, exit" || yesSelected == noSelected {
		return nil
	}
	d := &screen.Dialog{
		Header: "Accessing workspace", Question: question + "\n" + tail[5], Detail: detail,
		Options: []screen.DialogOption{{Key: "o1", Label: yes}, {Key: "o2", Label: no}},
	}
	if noSelected {
		d.Cursor = 1
	}
	d.Rev = d.ComputeRev()
	return d
}
