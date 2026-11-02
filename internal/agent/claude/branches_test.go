package claude

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// treeTranscript writes records as "uuid<parent" (parent "-" for none),
// typed by the uuid's first letter: p prompt, a assistant, r tool result,
// s turn end, c compaction.
func treeTranscript(t *testing.T, recs ...string) (string, []int64) {
	t.Helper()
	var b strings.Builder
	var offs []int64
	for _, rec := range recs {
		u, parent, _ := strings.Cut(rec, "<")
		p := `"` + parent + `"`
		if parent == "-" {
			p = "null"
		}
		var line string
		switch u[0] {
		case 'p':
			line = fmt.Sprintf(`{"type":"user","uuid":%q,"parentUuid":%s,"message":{"role":"user","content":"hello %s"}}`, u, p, u)
		case 'a':
			line = fmt.Sprintf(`{"type":"assistant","uuid":%q,"parentUuid":%s,"message":{"role":"assistant","content":[{"type":"tool_use","id":"t_%s","name":"Bash","input":{}}]}}`, u, p, u)
		case 'r':
			line = fmt.Sprintf(`{"type":"user","uuid":%q,"parentUuid":%s,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":"ok"}]}}`, u, p)
		case 's':
			line = fmt.Sprintf(`{"type":"system","subtype":"turn_duration","uuid":%q,"parentUuid":%s}`, u, p)
		case 'c':
			line = fmt.Sprintf(`{"type":"system","subtype":"compact_boundary","uuid":%q,"parentUuid":null,"logicalParentUuid":%q,"content":"Conversation compacted"}`, u, parent)
		}
		offs = append(offs, int64(b.Len()))
		b.WriteString(line + "\n")
	}
	path := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return path, offs
}

func branchMarks(t *testing.T, tr *Transcript) []string {
	t.Helper()
	b, err := tr.Read(1 << 30)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, it := range b.Items {
		if it.NoticeKind == "branch" {
			out = append(out, it.Text)
		}
	}
	return out
}

func TestBranches(t *testing.T) {
	path, offs := treeTranscript(t,
		"p1<-", "a1<p1",
		// Two tool calls at once: each result points back at its call.
		"a2<a1", "r1<a1", "r2<a2", "s1<r2",
		// Interrupted before any answer, then sent again from before it.
		"p2<s1", "p3<s1", "a3<p3", "s2<a3",
		// A compaction points back logically, at what came before /compact.
		"p4<s2", "c1<p1", "p5<c1",
	)
	want := fmt.Sprintf("%d %d", offs[6], offs[7]) // p2 left behind, at p3
	if got := branchMarks(t, OpenTranscript(path, "", "")); len(got) != 1 || got[0] != want {
		t.Fatalf("branches %q, want [%s]", got, want)
	}

	// Resumed after p2 (the daemon restarted): still noticed.
	tr := OpenTranscript(path, "", "")
	tr.Read(int64(offs[7])) // up to p3
	resumed := OpenTranscript(path, tr.History(), fmt.Sprint(offs[7]))
	if got := branchMarks(t, resumed); len(got) != 1 || got[0] != want {
		t.Fatalf("resumed: branches %q", got)
	}
}
