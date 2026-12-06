package codex

import "testing"

// Delivery screens are what the daemon reads after a send (docs/protocol.md
// §8.1). deliver_command_center is derived: testdata had no recorded Agent
// command center or slash popup. It follows Codex's command center (title,
// status tabs, task list, help footer) and replaces the composer. The "›"
// on a task row is the selection, not the shaded prompt box.
func TestDeliveryScreens(t *testing.T) {
	const wrapped = "please check the build in /home/me/project\nand reply with the word done only\nafter the tests finish"
	cases := []struct {
		name  string
		input bool
		draft string
		lines int
	}{
		{"deliver_oneline", true, "reply with the word done", 1},
		{"deliver_wrapped", true, wrapped, 3},
		{"deliver_image", true, "[Image #1] look at this", 1},
		{"deliver_working_empty", true, "", 0},
		{"deliver_queued", true, "", 0},
		{"deliver_command_center", false, "", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			st := screenOf(t, c.name)
			if (st.Dialog != nil) || st.InputVisible != c.input || st.Draft != c.draft || st.DraftLines != c.lines {
				t.Errorf("input=%v dialog=%v draft=%q lines=%d, want input=%v draft=%q lines=%d",
					st.InputVisible, st.Dialog != nil, st.Draft, st.DraftLines, c.input, c.draft, c.lines)
			}
		})
	}
}
