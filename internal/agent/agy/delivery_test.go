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
func TestDeliveryScreens(t *testing.T) {
	const wrapped = "please check the build in /home/me/project\nand reply with the word done only\nafter the tests finish"
	cases := []struct {
		name  string
		draft string
		lines int
	}{
		{"deliver_oneline", "reply with the word done", 1},
		{"deliver_wrapped", wrapped, 3},
		{"deliver_working_empty", "", 0},
		{"deliver_queued", "", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			st := ParseScreen(deliveryScreen(t, c.name))
			if st.Dialog != nil || !st.InputVisible || st.Draft != c.draft || st.DraftLines != c.lines {
				t.Errorf("input=%v dialog=%v draft=%q lines=%d, want input draft=%q lines=%d",
					st.InputVisible, st.Dialog != nil, st.Draft, st.DraftLines, c.draft, c.lines)
			}
		})
	}
}
