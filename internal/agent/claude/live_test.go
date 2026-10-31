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
		if got := (Adapter{}).LiveText(screenFixture(t, c.name, "ansi")); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}

// Three paragraphs and an English sentence, read just before the block was
// written to the transcript: the text matches what was written.
func TestLiveTextWholeAnswer(t *testing.T) {
	got := (Adapter{}).LiveText(screenFixture(t, "live_writing_long", "ansi"))
	want := strings.TrimSpace(screenFixture(t, "live_writing_long", "want"))
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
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
		{[]string{"  see https://exa", "  mple.com/a/b"}, "see https://example.com/a/b"},
		{[]string{"  篝火是玩家最重", "  要的据点。"}, "篝火是玩家最重要的据点。"},
		// Chinese that would not have fit after Chinese: a break in the text.
		{[]string{"  第一行。", "  第二行有七个字"}, "第一行。\n第二行有七个字"},
		// Paragraphs and list items keep their breaks; a wrapped item's
		// hanging indent goes.
		{[]string{"  intro", "", "  - one two", "    three"}, "intro\n\n- one two three"},
	}
	for _, c := range cases {
		if got := unwrap(c.lines, 16); got != c.want {
			t.Errorf("%q: got %q, want %q", c.lines, got, c.want)
		}
	}
}
