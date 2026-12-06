package agy

import (
	"os"
	"testing"
)

func deliveryScreen(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/screens/" + name + ".ansi.txt")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Delivery screens are what the daemon reads after a send (docs/protocol.md
// §8.1). deliver_wrapped and deliver_queued are derived: recorded agy
// editors are one row, and testdata has no queue screen. The wrap keeps
// the recorded prompt color and rules, with two continuation rows aligned
// under the text. The queue block uses agy's "Queued Messages" label above
// an empty editor.
//
// The parser reads a multi-row editor as "box not on screen" (it may be a
// picker). For delivery that is the safe side: the daemon answers
// not_confirmed and presses nothing more. Without a recorded multi-row agy
// editor the parser stays as it is.
func TestDeliveryScreens(t *testing.T) {
	cases := []struct {
		name  string
		draft string
		lines int
		input bool
	}{
		{"deliver_oneline", "reply with the word done", 1, true},
		{"deliver_wrapped", "", 0, false},
		{"deliver_working_empty", "", 0, true},
		{"deliver_queued", "", 0, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			st := ParseScreen(deliveryScreen(t, c.name))
			if st.Dialog != nil || st.InputVisible != c.input || st.Draft != c.draft || st.DraftLines != c.lines {
				t.Errorf("input=%v dialog=%v draft=%q lines=%d, want input=%v draft=%q lines=%d",
					st.InputVisible, st.Dialog != nil, st.Draft, st.DraftLines, c.input, c.draft, c.lines)
			}
		})
	}
}
