// Package screen parses terminal screens read from the host: ANSI styling
// and agent-independent helpers for dialogs and input boxes.
package screen

import (
	"strconv"
	"strings"
)

// Span is a run of text with one style.
type Span struct {
	Text   string
	Dim    bool
	Bold   bool
	Italic bool
	// Reverse video (SGR 7): how some agents mark a selection.
	Reverse bool
	// Foreground color as written, e.g. "38;2;153;153;153"; empty for default.
	FG string
	// Background color as written, e.g. "48;2;65;65;65"; empty for default.
	BG string
}

// Line is one screen row.
type Line struct {
	Spans []Span
}

// Text returns the row's plain text.
func (l Line) Text() string {
	var b strings.Builder
	for _, s := range l.Spans {
		b.WriteString(s.Text)
	}
	return b.String()
}

// Parse splits an ANSI-formatted screen (as read with format "ansi") into
// styled lines. Only SGR sequences are interpreted; other escape sequences
// (OSC hyperlinks, cursor movement) are dropped. A plain-text screen parses
// into unstyled lines.
func Parse(s string) []Line {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	raw := strings.Split(s, "\n")
	lines := make([]Line, 0, len(raw))
	var st Span // style carries across lines, as in a terminal
	for _, r := range raw {
		lines = append(lines, parseLine(r, &st))
	}
	return lines
}

func parseLine(s string, st *Span) Line {
	var line Line
	var text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			sp := *st
			sp.Text = text.String()
			line.Spans = append(line.Spans, sp)
			text.Reset()
		}
	}
	for i := 0; i < len(s); {
		c := s[i]
		if c != 0x1b {
			text.WriteByte(c)
			i++
			continue
		}
		if i+1 >= len(s) {
			break
		}
		switch s[i+1] {
		case '[': // CSI: parameters, then a final byte in 0x40–0x7e
			j := i + 2
			for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
				j++
			}
			if j >= len(s) {
				i = len(s)
				continue
			}
			if s[j] == 'm' {
				flush()
				applySGR(st, s[i+2:j])
			}
			i = j + 1
		case ']': // OSC: up to BEL or ST
			j := i + 2
			for j < len(s) && s[j] != 0x07 && !(s[j] == 0x1b && j+1 < len(s) && s[j+1] == '\\') {
				j++
			}
			if j < len(s) && s[j] == 0x1b {
				j++
			}
			i = j + 1
		default:
			i += 2
		}
	}
	flush()
	return line
}

func applySGR(st *Span, params string) {
	if params == "" {
		params = "0"
	}
	ps := strings.Split(params, ";")
	for k := 0; k < len(ps); k++ {
		n, _ := strconv.Atoi(ps[k])
		switch {
		case n == 0:
			*st = Span{}
		case n == 1:
			st.Bold = true
		case n == 2:
			st.Dim = true
		case n == 3:
			st.Italic = true
		case n == 22:
			st.Bold, st.Dim = false, false
		case n == 23:
			st.Italic = false
		case n == 7:
			st.Reverse = true
		case n == 27:
			st.Reverse = false
		case n == 39:
			st.FG = ""
		case (n >= 30 && n <= 37) || (n >= 90 && n <= 97):
			st.FG = ps[k]
		case n == 38 && k+1 < len(ps):
			// 38;5;N or 38;2;R;G;B
			end := k + 2
			if ps[k+1] == "2" {
				end = k + 4
			}
			if end < len(ps) {
				st.FG = strings.Join(ps[k:end+1], ";")
			}
			k = end
		case n == 49:
			st.BG = ""
		case (n >= 40 && n <= 47) || (n >= 100 && n <= 107):
			st.BG = ps[k]
		case n == 48 && k+1 < len(ps):
			// 48;5;N or 48;2;R;G;B
			end := k + 2
			if ps[k+1] == "2" {
				end = k + 4
			}
			if end < len(ps) {
				st.BG = strings.Join(ps[k:end+1], ";")
			}
			k = end
		}
	}
}

// IsRule reports whether a line is a horizontal rule (─ or ╌), used by TUIs
// to frame input boxes and dialogs.
func IsRule(text string) bool {
	t := strings.TrimSpace(text)
	if len([]rune(t)) < 10 {
		return false
	}
	for _, r := range t {
		if r != '─' && r != '╌' && r != '━' && r != '▔' {
			return false
		}
	}
	return true
}
