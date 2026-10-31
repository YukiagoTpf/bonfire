package agent

import "testing"

func TestLineDelta(t *testing.T) {
	for _, c := range []struct {
		old, new         string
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
