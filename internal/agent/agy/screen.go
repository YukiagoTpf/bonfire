package agy

import (
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/screen"
)

const maxScreenBytes = 256 << 10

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
	if len(ansi) > maxScreenBytes {
		return st, nil, false
	}
	rows := screen.Parse(ansi)
	lines := make([]string, len(rows))
	for i, row := range rows {
		lines[i] = strings.TrimSpace(row.Text())
	}
	end := len(lines)
	for end > 0 && lines[end-1] == "" {
		end--
	}
	if end > 0 && strings.HasPrefix(lines[end-1], "󰀄 ") {
		end--
	}
	if end == 0 {
		return st, nil, false
	}
	footer := lines[end-1]
	stock := stockStatusLine(rows[end-1])
	if !stock && (!strings.HasPrefix(footer, "󰝰 ") || !strings.Contains(footer, "󱙺 ")) {
		return st, nil, false
	}
	if panel, body, width := lastPanel(lines[:end-1]); panel != "" {
		switch panel {
		case "Question":
			if f := parseQuestionForm(body, width); f != nil {
				st.Dialog = f.dialog()
				return st, f, false
			}
		default:
			st.Dialog = permissionDialog(panel, body, width)
			if st.Dialog != nil {
				return st, nil, false
			}
		}
	}
	st.Dialog = trustDialog(lines[:end-1])
	if st.Dialog != nil {
		return st, nil, false
	}
	if strings.Contains(footer, " · initializing") || end < 4 || !screen.IsRule(lines[end-2]) {
		return st, nil, false
	}
	// Agy draws one row between the rules on an empty editor. If more
	// rows are present, input may be wrapped or a picker may be open.
	if !screen.IsRule(lines[end-4]) {
		return st, nil, false
	}
	row := rows[end-3]
	raw := row.Text()
	emptyPrompt = raw == ">"
	if len(row.Spans) == 0 || row.Spans[0].Bold {
		return st, nil, emptyPrompt
	}
	fg := row.Spans[0].FG
	if fg != "38;2;138;180;248" && !(stock && fg == "38;5;12") {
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
	if _, mode, ok := strings.Cut(footer, "󰒓 "); ok {
		switch name, _, _ := strings.Cut(mode, " · "); name {
		case "auto", "plan", "accept-edits":
			st.PermissionMode = name
		}
	}
	return st, nil, emptyPrompt
}

// The stock status line has a muted shortcut on the left and a dimmed
// model on the right. The custom status line uses the project/model icons.
func stockStatusLine(row screen.Line) bool {
	if len(row.Spans) != 2 {
		return false
	}
	hint, model := row.Spans[0], row.Spans[1]
	if hint.FG != "38;5;8" || !strings.HasSuffix(hint.Text, "  ") || !model.Dim || strings.TrimSpace(model.Text) == "" {
		return false
	}
	switch strings.TrimSpace(hint.Text) {
	case "? for shortcuts", "esc to cancel":
		return true
	default:
		return false
	}
}

// lastPanel takes only the framed panel at the bottom, below history.
// A resumed editor has its own rule below any panel left in scrollback.
func lastPanel(lines []string) (string, []string, int) {
	for i := len(lines) - 1; i > 0; i-- {
		if !screen.IsRule(lines[i]) {
			continue
		}
		switch lines[i-1] {
		case "Question", "Command", "Create file", "Pending edit":
			return lines[i-1], lines[i+1:], screen.Width(lines[i])
		}
		break
	}
	return "", nil, 0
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
	if len(tail) != 7 || tail[0] != "↑/↓ Navigate · enter Confirm" ||
		tail[3] != detail || tail[4] != question || tail[6] != "Accessing workspace:" {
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
