package claude

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Claude Code changes the model and the effort for one session from its
// pickers: /effort is a slider, /model a list; "s" applies the choice to
// this session only, where Enter would make it the user's default
// (docs/features.md §3.9). Each key is checked on screen before the next.

// SetEffort moves the /effort slider to effort and applies it.
func (Adapter) SetEffort(ctx context.Context, d agent.Driver, effort string) (*pb.SessionMeta, error) {
	// Claude's note on /effort goes into the transcript at once.
	return nil, setEffort(ctx, d, effort)
}

func setEffort(ctx context.Context, d agent.Driver, effort string) error {
	if err := d.Command(ctx, "/effort"); err != nil {
		return err
	}
	texts, ok := agent.Await(ctx, d, func(t []string) bool { _, ok := readSlider(t); return ok })
	if !ok {
		return fmt.Errorf("%w: the effort slider did not open", agent.ErrNotConfirmed)
	}
	s, _ := readSlider(texts)
	target := indexOf(s.levels, effort)
	if target < 0 {
		d.Keys(ctx, "esc")
		return fmt.Errorf("%w: effort %q (Claude offers %s)", agent.ErrNoSuchOption, effort, strings.Join(s.levels, ", "))
	}
	for range 2 * len(s.levels) {
		if s.at == target {
			break
		}
		key := "right"
		if target < s.at {
			key = "left"
		}
		from := s.at
		if err := d.Keys(ctx, key); err != nil {
			return err
		}
		texts, ok = agent.Await(ctx, d, func(t []string) bool { n, ok := readSlider(t); return ok && n.at != from })
		if !ok {
			break
		}
		s, _ = readSlider(texts)
	}
	if s.at != target {
		d.Keys(ctx, "esc")
		return fmt.Errorf("%w: the slider did not reach %s", agent.ErrNotConfirmed, effort)
	}
	return apply(ctx, d, "/effort", func(note string) bool {
		rest, ok := strings.CutPrefix(note, "Set effort level to ")
		return ok && strings.HasPrefix(rest, effort+" ")
	})
}

// SetModel moves the /model list to the option labelled model and applies
// it.
func (Adapter) SetModel(ctx context.Context, d agent.Driver, model string) (*pb.SessionMeta, error) {
	return nil, setModel(ctx, d, model)
}

func setModel(ctx context.Context, d agent.Driver, model string) error {
	if err := d.Command(ctx, "/model"); err != nil {
		return err
	}
	texts, ok := agent.Await(ctx, d, func(t []string) bool { _, ok := readModels(t); return ok })
	if !ok {
		return fmt.Errorf("%w: the model list did not open", agent.ErrNotConfirmed)
	}
	all, at, err := listAll(ctx, d, texts)
	if err != nil {
		d.Keys(ctx, "esc")
		return err
	}
	i := matchOption(all, model)
	if i < 0 {
		d.Keys(ctx, "esc")
		return fmt.Errorf("%w: model %q", agent.ErrNoSuchOption, model)
	}
	target, total := all[i].num, len(all)
	// The list wraps around: go the short way, and look after each key.
	for range 2 * total {
		if at == target {
			break
		}
		key := "down"
		if (at-target+total)%total < (target-at+total)%total {
			key = "up"
		}
		if err := d.Keys(ctx, key); err != nil {
			return err
		}
		from := at
		texts, ok = agent.Await(ctx, d, func(t []string) bool { o, ok := readModels(t); return ok && cursorNum(o) != from })
		if !ok {
			break
		}
		opts, _ := readModels(texts)
		at = cursorNum(opts)
	}
	if at != target {
		d.Keys(ctx, "esc")
		return fmt.Errorf("%w: the list did not reach %s", agent.ErrNotConfirmed, model)
	}
	return apply(ctx, d, "/model", func(note string) bool { return strings.HasPrefix(note, "Set model to ") })
}

// listAll reads every option of the open /model list. It shows ten at a
// time ("… +5 models" under them) and wraps around, so the cursor goes
// down until every number has been on screen. It returns the options in
// order and the number the cursor ends on.
func listAll(ctx context.Context, d agent.Driver, texts []string) ([]option, int, error) {
	seen := map[int]option{}
	total := 0
	for range 100 {
		opts, ok := readModels(texts)
		if !ok {
			return nil, 0, fmt.Errorf("%w: the model list closed", agent.ErrNotConfirmed)
		}
		for _, o := range opts {
			o.cursor = false
			seen[o.num] = o
		}
		total = max(total, opts[len(opts)-1].num+moreBelow(texts))
		at := cursorNum(opts)
		if len(seen) >= total {
			out := make([]option, 0, total)
			for n := 1; n <= total; n++ {
				o, ok := seen[n]
				if !ok {
					return nil, 0, fmt.Errorf("%w: option %d of the model list not seen", agent.ErrNotConfirmed, n)
				}
				o.cursor = n == at
				out = append(out, o)
			}
			return out, at, nil
		}
		if err := d.Keys(ctx, "down"); err != nil {
			return nil, 0, err
		}
		texts, ok = agent.Await(ctx, d, func(t []string) bool { o, ok := readModels(t); return ok && cursorNum(o) != at })
		if !ok {
			return nil, 0, fmt.Errorf("%w: the model list did not move", agent.ErrNotConfirmed)
		}
	}
	return nil, 0, fmt.Errorf("%w: the model list is too long", agent.ErrNotConfirmed)
}

// Models reads the whole /model list and closes it. When Claude talks to a
// gateway but was started without listing its models, the gateway's other
// models follow, to be picked by resuming the session with them.
func (a *Adapter) Models(ctx context.Context, d agent.Driver) ([]*pb.ModelOption, error) {
	if err := d.Command(ctx, "/model"); err != nil {
		return nil, err
	}
	texts, ok := agent.Await(ctx, d, func(t []string) bool { _, ok := readModels(t); return ok })
	if !ok {
		return nil, fmt.Errorf("%w: the model list did not open", agent.ErrNotConfirmed)
	}
	opts, _, err := listAll(ctx, d, texts)
	if err := errors.Join(err, d.Keys(ctx, "esc")); err != nil {
		return nil, err
	}
	agent.Await(ctx, d, func(t []string) bool { _, open := readModels(t); return !open })
	out := make([]*pb.ModelOption, len(opts))
	have := map[string]bool{}
	discovered := false
	for i, o := range opts {
		out[i] = &pb.ModelOption{Label: o.label, Description: o.description, Current: o.current}
		have[o.label] = true
		discovered = discovered || strings.HasPrefix(o.description, "From gateway")
	}
	if base, token := gateway(a.ConfigDir); !discovered && base != "" && token != "" {
		if more, err := gatewayModels(ctx, base, token); err == nil {
			for _, m := range more {
				// The list names models by id or as Claude shows them.
				if have[m.Label] || have[shownName(m.Label)] {
					continue
				}
				m.Relaunch = true
				out = append(out, m)
			}
		}
	}
	return out, nil
}

// apply presses "s" and waits for the picker to close with Claude's note
// on the command that opened it.
func apply(ctx context.Context, d agent.Driver, command string, said func(note string) bool) error {
	if err := d.Keys(ctx, "s"); err != nil {
		return err
	}
	if _, ok := agent.Await(ctx, d, func(t []string) bool { return said(noteAfter(t, command)) }); !ok {
		if t, err := agent.ScreenTexts(ctx, d); err == nil {
			if _, open := readSlider(t); open {
				d.Keys(ctx, "esc")
			} else if _, open := readModels(t); open {
				d.Keys(ctx, "esc")
			}
		}
		return fmt.Errorf("%w: Claude did not say so after %s", agent.ErrNotConfirmed, command)
	}
	return nil
}

// noteAfter returns the note (⎿) under the last echo of command, its
// wrapped lines joined; "" while a picker is open.
func noteAfter(texts []string, command string) string {
	if _, open := readSlider(texts); open {
		return ""
	}
	if _, open := readModels(texts); open {
		return ""
	}
	at := -1
	for i, t := range texts {
		if strings.HasPrefix(t, "❯ "+command) {
			at = i
		}
	}
	if at < 0 {
		return ""
	}
	// "  ⎿  Set …", then lines indented as far as its text.
	var b strings.Builder
	indent := ""
	for _, t := range texts[at+1:] {
		s := strings.TrimSpace(t)
		if indent == "" {
			k := strings.Index(t, "⎿")
			if k < 0 {
				continue
			}
			rest := t[k+len("⎿"):]
			s = strings.TrimSpace(rest)
			indent = strings.Repeat(" ", displayWidth(t[:k])+1+len(rest)-len(strings.TrimLeft(rest, " ")))
		} else if s == "" || !strings.HasPrefix(t, indent) || strings.HasPrefix(t, indent+" ") {
			break
		} else {
			b.WriteString(" ")
		}
		b.WriteString(s)
	}
	return b.String()
}

// --- reading the pickers

// slider is the /effort picker: levels in a row and the one marked.
type slider struct {
	levels []string
	at     int
}

// readSlider finds the effort slider: under "Faster … Smarter", a rule
// with a marker (▲) over the row of levels.
func readSlider(texts []string) (slider, bool) {
	for i := 0; i+2 < len(texts); i++ {
		if !strings.Contains(texts[i], "Faster") || !strings.Contains(texts[i], "Smarter") {
			continue
		}
		rule := texts[i+1]
		k := strings.IndexRune(rule, '▲')
		if k < 0 {
			continue
		}
		mark := displayWidth(rule[:k])
		var s slider
		best := -1
		for _, w := range words(texts[i+2]) {
			s.levels = append(s.levels, w.text)
			mid := w.col + displayWidth(w.text)/2
			if best < 0 || abs(mid-mark) < best {
				best, s.at = abs(mid-mark), len(s.levels)-1
			}
		}
		return s, len(s.levels) > 0
	}
	return slider{}, false
}

type word struct {
	text string
	col  int
}

// words splits a line at spaces, with each word's terminal column.
func words(line string) []word {
	var out []word
	col, start := 0, -1
	var cur strings.Builder
	for _, r := range line + " " {
		if r == ' ' {
			if start >= 0 {
				out = append(out, word{cur.String(), start})
				cur.Reset()
				start = -1
			}
		} else {
			if start < 0 {
				start = col
			}
			cur.WriteRune(r)
		}
		col += displayWidth(string(r))
	}
	return out
}

// option is one model in the /model list.
type option struct {
	num                int
	label, description string
	current, cursor    bool
}

// A row: the cursor (❯), or an arrow when more rows are above (↑) or
// below (↓), then the option's number.
var (
	modelRe = regexp.MustCompile(`^\s*(?:([❯↑↓])\s+)?(\d+)\.\s+(.*)$`)
	moreRe  = regexp.MustCompile(`^\s*… \+(\d+) models?\b`)
)

// readModels finds the /model list: numbered options under "Select model",
// the cursor (❯) on one, a tick (✔) on the one in use. Descriptions
// wrap in a column on the right. It shows ten at a time; see moreBelow.
func readModels(texts []string) ([]option, bool) {
	start := -1
	for i, t := range texts {
		if strings.Contains(t, "Select model") {
			start = i
		}
	}
	if start < 0 {
		return nil, false
	}
	var opts []option
	for _, t := range texts[start+1:] {
		if m := modelRe.FindStringSubmatch(t); m != nil {
			label, desc, _ := strings.Cut(m[3], "  ")
			num, _ := strconv.Atoi(m[2])
			o := option{num: num, cursor: m[1] == "❯"}
			label, o.current = strings.CutSuffix(strings.TrimSpace(label), "✔")
			o.label, o.description = strings.TrimSpace(label), strings.TrimSpace(desc)
			opts = append(opts, o)
			continue
		}
		if len(opts) == 0 {
			continue
		}
		s := strings.TrimSpace(t)
		if s == "" || !strings.HasPrefix(t, "        ") {
			break
		}
		last := &opts[len(opts)-1]
		last.description = strings.TrimSpace(last.description + " " + s)
	}
	return opts, len(opts) > 0
}

// moreBelow reads how many options the open /model list has below those
// on screen ("… +5 models").
func moreBelow(texts []string) int {
	for _, t := range texts {
		if m := moreRe.FindStringSubmatch(t); m != nil {
			n, _ := strconv.Atoi(m[1])
			return n
		}
	}
	return 0
}

func cursorOf(opts []option) int {
	for i, o := range opts {
		if o.cursor {
			return i
		}
	}
	return -1
}

// cursorNum is the number of the option under the cursor, or -1.
func cursorNum(opts []option) int {
	if i := cursorOf(opts); i >= 0 {
		return opts[i].num
	}
	return -1
}

// matchOption finds the option labelled want; a label cut short on a
// narrow screen ("Default (recommende…") matches what it starts with.
func matchOption(opts []option, want string) int {
	for i, o := range opts {
		if o.label == want {
			return i
		}
	}
	for i, o := range opts {
		a, cutA := strings.CutSuffix(o.label, "…")
		b, cutB := strings.CutSuffix(want, "…")
		if (cutA && strings.HasPrefix(b, a)) || (cutB && strings.HasPrefix(a, b)) {
			return i
		}
	}
	return -1
}

func indexOf(list []string, s string) int {
	for i, v := range list {
		if v == s {
			return i
		}
	}
	return -1
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
