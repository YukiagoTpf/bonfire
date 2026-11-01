package agent

import (
	"strings"
	"unicode/utf8"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Tool is what a tool call is about (Item.tool_kind and the
// fields after it) for the apps' summaries; see docs/protocol.md §6.1.
type Tool struct {
	Kind    pb.ToolKind
	Summary string
	Path    string
	Added   uint32
	Removed uint32
	// For an edit, the change (Item.diff): see EditDiff.
	Diff string
}

// maxDiff is where a change shown with a tool call is cut.
const maxDiff = 24 << 10

// Apply copies the description onto a tool-use item.
func (t Tool) Apply(it *pb.Item) *pb.Item {
	it.ToolKind = t.Kind
	if it.ToolKind == pb.ToolKind_TOOL_KIND_UNSPECIFIED {
		it.ToolKind = pb.ToolKind_TOOL_KIND_OTHER
	}
	it.ToolSummary = Brief(t.Summary, 120)
	it.FilePath = t.Path
	it.LinesAdded, it.LinesRemoved = t.Added, t.Removed
	it.Diff = cutDiff(t.Diff)
	return it
}

// Brief is the first non-empty line of s, cut at n runes.
func Brief(s string, n int) string {
	for _, line := range strings.Split(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			if utf8.RuneCountInString(line) > n {
				return string([]rune(line)[:n-1]) + "…"
			}
			return line
		}
	}
	return ""
}

// LineDelta counts the lines an edit replacing old with new adds and
// removes, leaving out the lines they share at the start and the end.
func LineDelta(old, new string) (added, removed uint32) {
	a, b := lines(old), lines(new)
	for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
		a, b = a[1:], b[1:]
	}
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	return uint32(len(b)), uint32(len(a))
}

// DiffDelta counts the added and removed lines of a unified diff.
func DiffDelta(diff string) (added, removed uint32) {
	for _, l := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(l, "+++"), strings.HasPrefix(l, "---"):
		case strings.HasPrefix(l, "+"):
			added++
		case strings.HasPrefix(l, "-"):
			removed++
		}
	}
	return added, removed
}

// Lines counts the lines of a file's content.
func Lines(s string) uint32 { return uint32(len(lines(s))) }

func lines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// diffContext is how many unchanged lines show around a change.
const diffContext = 3

// EditDiff is the change from old to new, line by line, as Item.diff
// has it: unchanged lines only near the changed ones.
func EditDiff(old, new string) string {
	return render(diffLines(lines(old), lines(new)))
}

// JoinDiffs puts the diffs of several edits to one file together.
func JoinDiffs(diffs ...string) string {
	var out []string
	for _, d := range diffs {
		if d != "" {
			out = append(out, d)
		}
	}
	return strings.Join(out, "\n@@\n")
}

// AddedDiff shows content as all new; RemovedDiff as all gone.
func AddedDiff(content string) string   { return prefixed("+", content) }
func RemovedDiff(content string) string { return prefixed("-", content) }

func prefixed(p, content string) string {
	ls := lines(content)
	for i, l := range ls {
		ls[i] = p + l
	}
	return strings.Join(ls, "\n")
}

// UnifiedDiff keeps a unified diff's hunks without its file headers.
func UnifiedDiff(diff string) string {
	var out []string
	for _, l := range lines(diff) {
		switch {
		case strings.HasPrefix(l, "+++"), strings.HasPrefix(l, "---"), strings.HasPrefix(l, "diff "),
			strings.HasPrefix(l, "index "), strings.HasPrefix(l, `\`):
		case strings.HasPrefix(l, "@@"), strings.HasPrefix(l, "+"), strings.HasPrefix(l, "-"), strings.HasPrefix(l, " "):
			out = append(out, l)
		case l == "":
			out = append(out, " ")
		}
	}
	return strings.Join(out, "\n")
}

type diffOp struct {
	kind byte // ' ', '-', '+'
	line string
}

// diffLines lines a and b up by their longest common subsequence, past
// the lines they share at both ends. Too large a middle shows as all
// removed, then all added.
func diffLines(a, b []string) []diffOp {
	p := 0
	for p < len(a) && p < len(b) && a[p] == b[p] {
		p++
	}
	s := 0
	for s < len(a)-p && s < len(b)-p && a[len(a)-1-s] == b[len(b)-1-s] {
		s++
	}
	var ops []diffOp
	for _, l := range a[:p] {
		ops = append(ops, diffOp{' ', l})
	}
	x, y := a[p:len(a)-s], b[p:len(b)-s]
	if len(x)*len(y) > 1<<18 {
		for _, l := range x {
			ops = append(ops, diffOp{'-', l})
		}
		for _, l := range y {
			ops = append(ops, diffOp{'+', l})
		}
	} else {
		// lcs[i][j]: the longest common subsequence of x[i:] and y[j:].
		lcs := make([][]int, len(x)+1)
		for i := range lcs {
			lcs[i] = make([]int, len(y)+1)
		}
		for i := len(x) - 1; i >= 0; i-- {
			for j := len(y) - 1; j >= 0; j-- {
				if x[i] == y[j] {
					lcs[i][j] = lcs[i+1][j+1] + 1
				} else {
					lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
				}
			}
		}
		i, j := 0, 0
		for i < len(x) || j < len(y) {
			switch {
			case i < len(x) && j < len(y) && x[i] == y[j]:
				ops = append(ops, diffOp{' ', x[i]})
				i, j = i+1, j+1
			case i < len(x) && (j == len(y) || lcs[i+1][j] >= lcs[i][j+1]):
				ops = append(ops, diffOp{'-', x[i]})
				i++
			default:
				ops = append(ops, diffOp{'+', y[j]})
				j++
			}
		}
	}
	for _, l := range a[len(a)-s:] {
		ops = append(ops, diffOp{' ', l})
	}
	return ops
}

// render writes the changed lines with diffContext unchanged lines
// around them; longer runs of unchanged lines become "@@".
func render(ops []diffOp) string {
	near := make([]bool, len(ops))
	for i, o := range ops {
		if o.kind == ' ' {
			continue
		}
		for k := max(0, i-diffContext); k <= min(len(ops)-1, i+diffContext); k++ {
			near[k] = true
		}
	}
	var out []string
	gap := false
	for i, o := range ops {
		if !near[i] {
			gap = len(out) > 0
			continue
		}
		if gap {
			out = append(out, "@@")
			gap = false
		}
		out = append(out, string(o.kind)+o.line)
	}
	return strings.Join(out, "\n")
}

// cutDiff cuts a diff at maxDiff, on a line, marking the cut.
func cutDiff(d string) string {
	if len(d) <= maxDiff {
		return d
	}
	cut := strings.LastIndexByte(d[:maxDiff], '\n')
	if cut < 0 {
		return ""
	}
	return d[:cut] + "\n@@"
}
