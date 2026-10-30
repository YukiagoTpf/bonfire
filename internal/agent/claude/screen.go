package claude

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/screen"
)

// ScreenState is what the visible screen says about Claude Code's input.
type ScreenState struct {
	// A dialog holds the keyboard; nil if none.
	Dialog *Dialog
	// The prompt box is on screen.
	InputVisible bool
	// Text typed into the prompt box but not sent. Gray suggestions are not
	// drafts.
	Draft      string
	DraftLines int
}

// Dialog is a selection dialog parsed from the screen.
type Dialog struct {
	Header   string
	Question string
	Detail   string
	Options  []DialogOption
	// Index into Options of the highlighted option.
	Cursor   int
	Numbered bool
	// Hash of header, question and option labels, without the cursor.
	Rev string
}

type DialogOption struct {
	// "1", "2", ... for numbered options; "o1", "o2", ... otherwise.
	Key    string
	Label  string
	Detail string
	// "", "type_something" (opens a text field) or "chat".
	Kind string
	// "on" / "off" for checkbox options, "" otherwise.
	Check string
}

var (
	optionRe   = regexp.MustCompile(`^(\s*)(?:❯\s+)?(\d+)\.\s+(.*\S)\s*$`)
	checkboxRe = regexp.MustCompile(`^\[([ ✔✓x])\]\s*(.*)$`)
	footerRe   = regexp.MustCompile(`Esc to cancel|Enter to confirm|Enter to select`)
)

// ParseScreen reads an ANSI screen (pane.read format "ansi", source
// "visible"). Plain text works too, but then every prompt-box text counts as
// a draft because gray suggestions cannot be told apart.
func ParseScreen(ansi string) *ScreenState {
	lines := screen.Parse(ansi)
	texts := make([]string, len(lines))
	for i, l := range lines {
		texts[i] = strings.TrimRight(l.Text(), "  ")
	}
	st := &ScreenState{}
	inputAt := findInputBox(texts)
	if d := findDialog(texts, inputAt); d != nil {
		st.Dialog = d
		return st
	}
	if inputAt >= 0 {
		st.InputVisible = true
		st.Draft, st.DraftLines = readDraft(lines, texts, inputAt)
	}
	return st
}

// findInputBox returns the index of the prompt line ("❯" + no-break space,
// or "!" in bash mode) framed by a rule above, or -1.
func findInputBox(texts []string) int {
	for i := len(texts) - 1; i > 0; i-- {
		t := texts[i]
		if (strings.HasPrefix(t, "❯ ") || t == "❯" || strings.HasPrefix(t, "! ")) && screen.IsRule(texts[i-1]) {
			return i
		}
	}
	return -1
}

func readDraft(lines []screen.Line, texts []string, at int) (string, int) {
	var parts []string
	for i := at; i < len(texts) && !screen.IsRule(texts[i]); i++ {
		var b strings.Builder
		for k, sp := range lines[i].Spans {
			text := sp.Text
			if i == at && k == 0 {
				// Drop the prompt glyph, keep "!" so bash mode shows as a draft.
				text = strings.TrimPrefix(text, "❯")
				text = strings.TrimPrefix(text, " ")
			}
			if !sp.Dim {
				b.WriteString(text)
			}
		}
		line := strings.TrimRight(b.String(), "  ")
		if i > at {
			line = strings.TrimPrefix(line, "  ")
		}
		parts = append(parts, line)
	}
	for len(parts) > 0 && strings.TrimSpace(parts[len(parts)-1]) == "" {
		parts = parts[:len(parts)-1]
	}
	draft := strings.Join(parts, "\n")
	if strings.TrimSpace(draft) == "" {
		return "", 0
	}
	return draft, len(parts)
}

// findDialog looks for a selection dialog below any prompt box.
func findDialog(texts []string, inputAt int) *Dialog {
	if d := findNumbered(texts, inputAt); d != nil {
		return d
	}
	return findList(texts, inputAt)
}

func findNumbered(texts []string, inputAt int) *Dialog {
	// The last numbered option on screen, below the prompt box.
	last := -1
	for i := len(texts) - 1; i > inputAt && i >= len(texts)-40; i-- {
		if optionRe.MatchString(texts[i]) {
			last = i
			break
		}
	}
	if last < 0 {
		return nil
	}
	indent := numberColumn(texts[last])
	// Walk up over options, their indented details, blanks and rules.
	first := last
	for i := last; i > inputAt; i-- {
		t := texts[i]
		if optionRe.MatchString(t) {
			first = i
			continue
		}
		if strings.TrimSpace(t) == "" || screen.IsRule(t) || leadingSpaces(t) > indent {
			continue
		}
		break
	}
	d := &Dialog{Numbered: true, Cursor: -1}
	for i := first; i <= last+3 && i < len(texts); i++ {
		t := texts[i]
		if m := optionRe.FindStringSubmatch(t); m != nil {
			opt := DialogOption{Key: m[2]}
			opt.Label, opt.Detail = splitDetail(m[3])
			if c := checkboxRe.FindStringSubmatch(opt.Label); c != nil {
				opt.Check, opt.Label = "off", c[2]
				if c[1] != " " {
					opt.Check = "on"
				}
			}
			opt.Kind = optionKind(opt.Label)
			if strings.Contains(t, "❯") {
				d.Cursor = len(d.Options)
			}
			d.Options = append(d.Options, opt)
			continue
		}
		isDetail := leadingSpaces(t) > indent && strings.TrimSpace(t) != "" && !screen.IsRule(t)
		if i > last && !isDetail {
			break
		}
		if len(d.Options) > 0 && isDetail {
			o := &d.Options[len(d.Options)-1]
			o.Detail = joinLine(o.Detail, strings.TrimSpace(t))
		}
	}
	if d.Cursor < 0 || len(d.Options) < 2 {
		return nil // a numbered list in the output, not a dialog
	}
	d.Question, d.Header, d.Detail = describe(texts, first, inputAt)
	d.Rev = rev(d)
	return d
}

// findList handles dialogs whose options carry no numbers (the folder trust
// prompt): a block of lines right above a footer, one marked with ❯.
func findList(texts []string, inputAt int) *Dialog {
	footer := -1
	for i := len(texts) - 1; i > inputAt && i >= len(texts)-6; i-- {
		if footerRe.MatchString(texts[i]) {
			footer = i
			break
		}
	}
	if footer < 0 {
		return nil
	}
	end := footer - 1
	for end > inputAt && strings.TrimSpace(texts[end]) == "" {
		end--
	}
	first := end
	for first-1 > inputAt && strings.TrimSpace(texts[first-1]) != "" && !screen.IsRule(texts[first-1]) {
		first--
	}
	d := &Dialog{Cursor: -1}
	for i := first; i <= end; i++ {
		t := strings.TrimSpace(texts[i])
		if strings.HasPrefix(t, "❯") {
			d.Cursor = len(d.Options)
			t = strings.TrimSpace(strings.TrimPrefix(t, "❯"))
		}
		label, detail := splitDetail(t)
		d.Options = append(d.Options, DialogOption{Key: fmt.Sprintf("o%d", len(d.Options)+1), Label: label, Detail: detail, Kind: optionKind(label)})
	}
	if d.Cursor < 0 || len(d.Options) < 2 {
		return nil
	}
	d.Question, d.Header, d.Detail = describe(texts, first, inputAt)
	d.Rev = rev(d)
	return d
}

// describe finds the question (nearest line above the options, preferring
// one with a question mark), the header (first line after the solid rule
// that opens the dialog) and the detail in between.
func describe(texts []string, optionsStart, inputAt int) (question, header, detail string) {
	// The dialog opens at the nearest solid rule above the options. If only
	// the question sits below it (the plan dialog splits its box in two),
	// the header is above the rule before that.
	top := inputAt + 1
	for i, seen := optionsStart-1, 0; i > inputAt; i-- {
		if isSolidRule(texts[i]) {
			top = i + 1
			if seen > 1 {
				break
			}
			seen = 0
			continue
		}
		if strings.TrimSpace(texts[i]) != "" && !screen.IsRule(texts[i]) {
			seen++
		}
	}
	var body []string
	for i := top; i < optionsStart; i++ {
		t := strings.TrimSpace(texts[i])
		if t == "" || screen.IsRule(t) {
			continue
		}
		body = append(body, t)
	}
	if len(body) == 0 {
		return "", "", ""
	}
	q := len(body) - 1
	for i := len(body) - 1; i >= 0 && i >= len(body)-4; i-- {
		if strings.Contains(body[i], "?") {
			q = i
			break
		}
	}
	question = body[q]
	if q > 0 {
		header = body[0]
		detail = strings.Join(body[1:q], "\n")
	}
	if utf8.RuneCountInString(detail) > 2000 {
		detail = string([]rune(detail)[:2000]) + "…"
	}
	return question, header, detail
}

// KeysFor returns the keys that pick an option: arrows from the current
// cursor, then Enter. For a "type_something" option the caller then types
// the text and presses Enter.
func (d *Dialog) KeysFor(key string) ([]string, error) {
	target := -1
	for i, o := range d.Options {
		if o.Key == key {
			target = i
		}
	}
	if target < 0 {
		return nil, fmt.Errorf("no option %q", key)
	}
	var keys []string
	for i := d.Cursor; i < target; i++ {
		keys = append(keys, "down")
	}
	for i := d.Cursor; i > target; i-- {
		keys = append(keys, "up")
	}
	return append(keys, "enter"), nil
}

// Proto converts the dialog for an interaction card.
func (d *Dialog) Proto() *pb.Dialog {
	out := &pb.Dialog{Header: d.Header, Question: d.Question, Detail: d.Detail, Rev: d.Rev}
	for _, o := range d.Options {
		out.Options = append(out.Options, &pb.DialogOption{Key: o.Key, Label: o.Label, Detail: o.Detail, Kind: o.Kind})
	}
	return out
}

func rev(d *Dialog) string {
	h := sha256.New()
	h.Write([]byte(d.Header + "\x00" + d.Question))
	for _, o := range d.Options {
		h.Write([]byte("\x00" + o.Key + "\x01" + o.Label + "\x01" + o.Check))
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

func optionKind(label string) string {
	l := strings.ToLower(strings.TrimSuffix(label, "."))
	switch {
	case l == "type something" || strings.HasPrefix(l, "type something"):
		return "type_something"
	case l == "chat about this":
		return "chat"
	}
	return ""
}

// splitDetail separates "Label · gray explanation".
func splitDetail(s string) (string, string) {
	if i := strings.Index(s, " · "); i > 0 {
		return strings.TrimSpace(s[:i]), strings.TrimSpace(s[i+len(" · "):])
	}
	return strings.TrimSpace(s), ""
}

func numberColumn(s string) int {
	m := optionRe.FindStringSubmatchIndex(s)
	if m == nil {
		return 0
	}
	return utf8.RuneCountInString(s[:m[4]])
}

func leadingSpaces(s string) int {
	return utf8.RuneCountInString(s) - utf8.RuneCountInString(strings.TrimLeft(s, "  "))
}

func isSolidRule(s string) bool {
	return screen.IsRule(s) && !strings.Contains(s, "╌")
}

func joinLine(a, b string) string {
	if a == "" {
		return b
	}
	return a + "\n" + b
}
