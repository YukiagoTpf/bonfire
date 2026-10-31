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
}

// Apply copies the description onto a tool-use item.
func (t Tool) Apply(it *pb.Item) *pb.Item {
	it.ToolKind = t.Kind
	if it.ToolKind == pb.ToolKind_TOOL_KIND_UNSPECIFIED {
		it.ToolKind = pb.ToolKind_TOOL_KIND_OTHER
	}
	it.ToolSummary = Brief(t.Summary, 120)
	it.FilePath = t.Path
	it.LinesAdded, it.LinesRemoved = t.Added, t.Removed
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
