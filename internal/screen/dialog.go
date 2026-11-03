package screen

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"unicode"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// State is what the visible screen says about an agent's input. Agent
// adapters produce it from their own screen layouts.
type State struct {
	// A dialog holds the keyboard; nil if none.
	Dialog *Dialog
	// The prompt box is on screen.
	InputVisible bool
	// Text typed into the prompt box but not sent. Gray suggestions are not
	// drafts.
	Draft      string
	DraftLines int
	// The gray text an agent offers in an empty prompt box as the next
	// message (Claude's prompt suggestions); "" if none, or if it is only
	// an example ("Try …").
	Suggestion string
	// The permission mode the screen shows, in the words of the agent's
	// transcript; "" when it does not show one. A mode switched on the
	// computer shows here before the transcript says it.
	PermissionMode string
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
	// Set when the dialog asks to allow something or is one question of
	// the agent's own form: the card is then a permission or question card
	// instead of the generic one (cards.go).
	Approval *Approval
	Ask      *Ask
	// Set when the dialog is one step of an agent's form of several
	// questions (Claude's AskUserQuestion without a hook). The dialog's
	// header, question and options are the step's.
	Form *Form
}

// Form tells where in a form of several questions the screen is.
type Form struct {
	// The questions' headers, in order, as the form shows them.
	Headers []string
	// The step showing: an index into Headers, or len(Headers) for the
	// review before submitting.
	Step  int
	Multi bool
	// The step's options come with previews: no typed answer, a note
	// instead.
	Preview bool
}

// Review reports whether the form shows its review.
func (f *Form) Review() bool { return f.Step >= len(f.Headers) }

// SameWords compares text as a screen shows it with the text it came from:
// wrapped anywhere, Markdown's emphasis marks gone.
func SameWords(a, b string) bool { return squash(a) == squash(b) }

// squash drops what SameWords ignores.
func squash(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || r == '*' || r == '`' {
			return -1
		}
		return r
	}, s)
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

// ComputeRev hashes header, question and options, without the cursor.
func (d *Dialog) ComputeRev() string {
	h := sha256.New()
	h.Write([]byte(d.Header + "\x00" + d.Question))
	for _, o := range d.Options {
		h.Write([]byte("\x00" + o.Key + "\x01" + o.Label + "\x01" + o.Check))
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

// KeysFor returns the keys that pick an option: arrows from the current
// cursor, then Enter. For a "type_something" option the caller then types
// the text and presses Enter.
func (d *Dialog) KeysFor(key string) ([]string, error) {
	keys, err := d.MoveTo(key)
	if err != nil {
		return nil, err
	}
	return append(keys, "enter"), nil
}

// MoveTo returns the arrows that move the cursor to an option.
func (d *Dialog) MoveTo(key string) ([]string, error) {
	target := -1
	for i, o := range d.Options {
		if o.Key == key {
			target = i
		}
	}
	if target < 0 {
		return nil, fmt.Errorf("no option %q", key)
	}
	if d.Cursor < 0 {
		return nil, fmt.Errorf("cursor position unknown")
	}
	var keys []string
	for i := d.Cursor; i < target; i++ {
		keys = append(keys, "down")
	}
	for i := d.Cursor; i > target; i-- {
		keys = append(keys, "up")
	}
	return keys, nil
}

// Proto converts the dialog for an interaction card.
func (d *Dialog) Proto() *pb.Dialog {
	out := &pb.Dialog{Header: d.Header, Question: d.Question, Detail: d.Detail, Rev: d.Rev}
	for _, o := range d.Options {
		out.Options = append(out.Options, &pb.DialogOption{Key: o.Key, Label: o.Label, Detail: o.Detail, Kind: o.Kind})
	}
	return out
}
