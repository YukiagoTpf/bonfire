package agent

import (
	"strings"
	"testing"
)

func TestLineDelta(t *testing.T) {
	for _, c := range []struct {
		old, new       string
		added, removed uint32
	}{
		{"a\nb\nc", "a\nB\nc", 1, 1},
		{"a\nc", "a\nb\nb2\nc", 2, 0},
		{"x", "", 0, 1},
		{"", "one\ntwo\n", 2, 0},
	} {
		if a, r := LineDelta(c.old, c.new); a != c.added || r != c.removed {
			t.Errorf("LineDelta(%q, %q) = +%d -%d, want +%d -%d", c.old, c.new, a, r, c.added, c.removed)
		}
	}
}

func TestDiffDelta(t *testing.T) {
	a, r := DiffDelta("--- a/x\n+++ b/x\n@@ -1,2 +1,3 @@\n a\n-b\n+B\n+c\n")
	if a != 2 || r != 1 {
		t.Fatalf("+%d -%d", a, r)
	}
}

func TestBrief(t *testing.T) {
	if got := Brief("\n  npm test\nmore", 20); got != "npm test" {
		t.Fatalf("%q", got)
	}
	if got := Brief("abcdef", 4); got != "abc…" {
		t.Fatalf("%q", got)
	}
}

func TestEditDiff(t *testing.T) {
	old := "a\nb\nc\nd\ne\nf\ng\nh\ni\nj"
	new := "a\nB\nc\nd\ne\nf\ng\nh\ni\nj\nk"
	want := " a\n-b\n+B\n c\n d\n e\n@@\n h\n i\n j\n+k"
	if got := EditDiff(old, new); got != want {
		t.Fatalf("EditDiff:\n%s\nwant:\n%s", got, want)
	}
	if got := EditDiff("x\ny", "x\nz\ny"); got != " x\n+z\n y" {
		t.Fatalf("insert: %q", got)
	}
	if got := JoinDiffs(AddedDiff("one\ntwo\n"), "", RemovedDiff("gone")); got != "+one\n+two\n@@\n-gone" {
		t.Fatalf("joined: %q", got)
	}
}

func TestUnifiedDiff(t *testing.T) {
	got := UnifiedDiff("--- a/x\n+++ b/x\n@@ -1,2 +1,3 @@\n a\n-b\n+B\n+c\n\\ No newline at end of file\n")
	if want := "@@ -1,2 +1,3 @@\n a\n-b\n+B\n+c"; got != want {
		t.Fatalf("%q, want %q", got, want)
	}
}

func TestCutDiff(t *testing.T) {
	long := strings.Repeat("+0123456789\n", 3000)
	got := cutDiff(long)
	if len(got) > maxDiff+3 || !strings.HasSuffix(got, "\n@@") || !strings.HasPrefix(got, "+0123456789\n") {
		t.Fatalf("cut to %d bytes, ends %q", len(got), got[len(got)-10:])
	}
}
