package claude

import (
	"strings"
	"testing"
)

func TestLiveText(t *testing.T) {
	cases := []struct {
		name string
		want string
	}{
		// Hard-wrapped Chinese, cut off mid-sentence while streaming.
		{"live_writing", "在《黑暗之魂》系列里，篝火是玩家最重要的据点。坐下休息可以回满生命值、补满原素瓶，这里也会成为死后的重生点。代价是，除首领等特殊敌人外，被击败的"},
		// A word moved down whole took the space before it.
		{"live_wrapped", "sleep 12 已经开始跑了，大约 12 秒后结束，跑完我会告诉你。"},
		{"live_thinking", ""},   // only the earlier prompt above the spinner
		{"live_tool", ""},       // a tool call runs
		{"live_done", ""},       // the answer is in the transcript now
		{"live_done_shell", ""}, // the done line wraps
		{"idle_done", ""},
		{"idle_fresh", ""},
		{"working", ""}, // side panel, waiting on a tool
	}
	for _, c := range cases {
		if got := (Adapter{}).LiveText(screenFixture(t, c.name, "ansi"), ""); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}

// Three paragraphs and an English sentence, read just before the block was
// written to the transcript: the text matches what was written.
func TestLiveTextWholeAnswer(t *testing.T) {
	got := (Adapter{}).LiveText(screenFixture(t, "live_writing_long", "ansi"), "")
	want := strings.TrimSpace(screenFixture(t, "live_writing_long", "want"))
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// An answer taller than the screen: once its head scrolls off, what is
// left continues what was read before. Every read is the start of what
// was written (Claude Code drops Markdown marks and the spaces of its
// layout on screen).
func TestLiveTextTallAnswer(t *testing.T) {
	bare := func(s string) string {
		return strings.Map(func(r rune) rune {
			if strings.ContainsRune(" \n`*#", r) {
				return -1
			}
			return r
		}, s)
	}
	want := bare(screenFixture(t, "live_tall", "want"))
	prev := ""
	for i, n := range []string{"live_tall_0", "live_tall_1", "live_tall_2", "live_tall_3"} {
		got := (Adapter{}).LiveText(screenFixture(t, n, "ansi"), prev)
		if !strings.HasPrefix(want, bare(got)) || len(got) <= len(prev) {
			t.Fatalf("%s (%d runes after %d):\n%s", n, len([]rune(got)), len([]rune(prev)), got)
		}
		if i == 0 && !strings.HasPrefix(got, "在魂系列里") {
			t.Fatalf("%s: the head is on screen, got %q", n, got)
		}
		prev = got
	}
	// What is left on screen must continue what was read.
	if got := (Adapter{}).LiveText(screenFixture(t, "live_tall_1", "ansi"), ""); got != "" {
		t.Errorf("nothing read before: %q", got)
	}
	if got := (Adapter{}).LiveText(screenFixture(t, "live_tall_1", "ansi"), "some other answer"); got != "" {
		t.Errorf("another answer before: %q", got)
	}
}

func TestUnwrap(t *testing.T) {
	cases := []struct {
		lines []string
		want  string
	}{
		// Latin words wrap at spaces.
		{[]string{"  one two three", "  four"}, "one two three four"},
		// Short lines are the text's own breaks.
		{[]string{"  one", "  two"}, "one\ntwo"},
		// A word longer than a line is cut where the line ends.
		{[]string{"  see https://ex", "  ample.com/a/b"}, "see https://example.com/a/b"},
		{[]string{"  篝火是玩家最重", "  要的据点。"}, "篝火是玩家最重要的据点。"},
		// ... short of a wide character that did not fit and a dropped space.
		{[]string{"  RPG 不同这里", "  没有人告诉你"}, "RPG 不同这里没有人告诉你"},
		// A word that just fit its line, then a Latin word moved down whole.
		{[]string{"  魂系 NPC", "  支线是很多玩家", "  RPG 不同"}, "魂系 NPC 支线是很多玩家 RPG 不同"},
		// Chinese that would not have fit after Chinese: a break in the text.
		{[]string{"  第一行。", "  第二行有七个字"}, "第一行。\n第二行有七个字"},
		// Paragraphs and list items keep their breaks; a wrapped item's
		// hanging indent goes.
		{[]string{"  intro", "", "  - one two", "    three"}, "intro\n\n- one two three"},
		{[]string{"  - 索拉尔。", "    他一心想找到太阳"}, "- 索拉尔。 他一心想找到太阳"},
	}
	for _, c := range cases {
		if got := unwrap(c.lines, 16); got != c.want {
			t.Errorf("%q: got %q, want %q", c.lines, got, c.want)
		}
	}
}

// A whole answer as Claude Code laid it out 50 columns wide: Latin words
// among Chinese, words cut at line ends and words moved down whole, a list
// with bold heads. Joined back, it is what was written, bold marks aside.
func TestUnwrapAnswer(t *testing.T) {
	lines := strings.Split(strings.TrimRight(screenFixture(t, "live_block_npc", "text"), "\n"), "\n")
	lines[0] = "  " + strings.TrimPrefix(lines[0], "⏺ ")
	want := strings.ReplaceAll(strings.TrimSpace(screenFixture(t, "live_block_npc", "want")), "**", "")
	if got := unwrap(lines, 50); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}
