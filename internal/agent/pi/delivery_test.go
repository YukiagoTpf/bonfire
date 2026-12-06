package pi

import "testing"

// Delivery screens are what the daemon reads after a send (docs/protocol.md
// §8.1). A queued message is the "Steering:" / "Follow-up:" lines above the
// editor (docs/protocol.md §6.5), not text in the box.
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
			st := screenOf(t, c.name)
			if st.Dialog != nil || !st.InputVisible || st.Draft != c.draft || st.DraftLines != c.lines {
				t.Errorf("input=%v dialog=%v draft=%q lines=%d, want input draft=%q lines=%d",
					st.InputVisible, st.Dialog != nil, st.Draft, st.DraftLines, c.draft, c.lines)
			}
		})
	}
}
