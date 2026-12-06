package claude

import "testing"

// Delivery screens are what the daemon reads after a send (docs/protocol.md
// §8.1). The box still holding the message, a wrap, a paste token, or an
// image tag must come back as the draft. A working agent with an empty box,
// including one that queued the message above the box, must not.
func TestDeliveryScreens(t *testing.T) {
	const wrapped = "please check the build in /home/me/project\nand reply with the word done only\nafter the tests finish"
	cases := []struct {
		name  string
		draft string
		lines int
	}{
		{"deliver_oneline", "reply with the word done", 1},
		{"deliver_wrapped", wrapped, 3},
		{"deliver_pasted", "[Pasted text #1 +12 lines]", 1},
		{"deliver_image", "[Image #1] look at this", 1},
		{"deliver_working_empty", "", 0},
		{"deliver_queued", "", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			st := ParseScreen(screenFixture(t, c.name, "ansi"))
			if st.Dialog != nil || !st.InputVisible || st.Draft != c.draft || st.DraftLines != c.lines {
				t.Errorf("input=%v dialog=%v draft=%q lines=%d, want input draft=%q lines=%d",
					st.InputVisible, st.Dialog != nil, st.Draft, st.DraftLines, c.draft, c.lines)
			}
		})
	}
}
