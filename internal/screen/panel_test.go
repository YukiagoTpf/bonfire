package screen

import (
	"reflect"
	"strings"
	"testing"
)

func TestClipRightPanel(t *testing.T) {
	// The divider is at column 12, in different spans and byte offsets.
	// A full-width composer below the pane can contain its own vertical bar.
	left := []string{"\x1b[44m中文\x1b[0m words  ", "│ 引用      ", "", "            ", "────────────"}
	right := []string{"\x1b[45m│menu\x1b[0m", "│", "", "│", "│"}
	rule := strings.Repeat("─", 30)
	composer := rule + "\n❯           │draft\n" + rule
	var rows []string
	for i := range left {
		rows = append(rows, left[i]+right[i])
	}
	lines := Parse(strings.Join(rows, "\n") + "\n" + composer)
	want := Parse(strings.Join(left, "\n") + "\n" + composer)
	ClipRightPanel(lines)
	if !reflect.DeepEqual(lines, want) {
		t.Fatalf("clipped spans %+v\nwant          %+v", lines, want)
	}
}

func TestClipRightPanelLeavesPreview(t *testing.T) {
	s := "text above the form\n───────────────\nchoose\nfirst       ┌────┐\nsecond      │view│\nthird       │view│\n            │view│\n            └────┘"
	got := Parse(s)
	ClipRightPanel(got)
	if !reflect.DeepEqual(got, Parse(s)) {
		t.Fatal("an option preview was clipped")
	}
}
