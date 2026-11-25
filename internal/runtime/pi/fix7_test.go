package pi

// Round-7 fixes: tests beyond the reviewer's repros (review7_test.go).

import (
	"testing"
)

// anchorFrom keeps the next cursor short of what came after the turn (m held
// message entries) on every path: the leaf moved to another branch, and a
// whole-session read where everything on the walk came after the turn.
func TestAnchorFromCursorStopsBeforeHeldOnEveryPath(t *testing.T) {
	entries := rawEntries(t,
		userEntry("u1", "c0", "one"), asstEntry("a1", "u1", "ok", "stop"),
		userEntry("u2", "a1", "two"), asstEntry("a2", "u2", "ok", "stop"),
	)
	for _, tc := range []struct {
		name         string
		in           []sessionEntry
		since        string
		full         bool
		k, m         int
		anchor, next string
		ok           bool
	}{
		{"other branch, nothing held", entries, "zz", false, 1, 0, "", "a2", true},
		{"other branch, the next turn held", entries, "zz", false, 1, 2, "", "a1", true},
		{"other branch, all of it held", entries[2:], "zz", false, 1, 2, "", "", false},
		{"other branch, more held than walked", entries[2:], "zz", false, 1, 5, "", "", false},
		{"whole session, all of it held", entries[2:], "", true, 1, 2, "", "", true},
		{"whole session, extension turn, next held", entries, "", true, 0, 2, "", "a1", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			anchor, next, ok := anchorFrom(tc.in, "a2", tc.since, tc.full, tc.k, tc.m)
			if anchor != tc.anchor || next != tc.next || ok != tc.ok {
				t.Errorf("anchorFrom = %q, %q, %v; want %q, %q, %v", anchor, next, ok, tc.anchor, tc.next, tc.ok)
			}
		})
	}
}
