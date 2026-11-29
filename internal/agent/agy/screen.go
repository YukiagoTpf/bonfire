package agy

import (
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/screen"
)

const maxScreenBytes = 256 << 10

// ParseScreen recognizes the workspace trust dialog and the terminal editor.
// Unknown overlays leave the editor unavailable.
func ParseScreen(ansi string) *screen.State {
	st := &screen.State{}
	if len(ansi) > maxScreenBytes {
		return st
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
		return st
	}
	footer := lines[end-1]
	if !strings.HasPrefix(footer, "󰝰 ") || !strings.Contains(footer, "󱙺 ") {
		return st
	}
	st.Dialog = trustDialog(lines[:end-1])
	if st.Dialog != nil {
		return st
	}
	if strings.Contains(footer, " · initializing") || end < 4 || !screen.IsRule(lines[end-2]) {
		return st
	}
	// Agy draws one row between the rules on an empty editor. If more
	// rows are present, input may be wrapped or a picker may be open.
	if !screen.IsRule(lines[end-4]) {
		return st
	}
	row := rows[end-3]
	if len(row.Spans) == 0 || row.Spans[0].Bold || row.Spans[0].FG != "38;2;138;180;248" {
		return st
	}
	raw := row.Text()
	if raw != ">" && !strings.HasPrefix(raw, "> ") {
		return st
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
	return st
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
