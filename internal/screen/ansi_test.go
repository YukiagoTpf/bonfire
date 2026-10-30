package screen

import "testing"

func TestParseStyles(t *testing.T) {
	in := "❯ \x1b[0m\x1b[2mTry \"fix lint\"\x1b[0m\n" +
		" \x1b[0m\x1b[38;2;177;185;249m❯ \x1b[0m\x1b[38;2;153;153;153m1. \x1b[0mYes\x1b[0m\r\n" +
		"\x1b]8;;https://example.com\x1b\\link\x1b]8;;\x1b\\ text"
	lines := Parse(in)
	if len(lines) != 3 {
		t.Fatalf("got %d lines", len(lines))
	}
	l0 := lines[0].Spans
	if len(l0) != 2 || l0[0].Dim || !l0[1].Dim || l0[1].Text != `Try "fix lint"` {
		t.Fatalf("line 0 spans %+v", l0)
	}
	if got := lines[1].Text(); got != " ❯ 1. Yes" {
		t.Fatalf("line 1 text %q", got)
	}
	if lines[1].Spans[1].FG != "38;2;177;185;249" {
		t.Fatalf("line 1 cursor color %+v", lines[1].Spans[1])
	}
	if got := lines[2].Text(); got != "link text" {
		t.Fatalf("OSC 8 not stripped: %q", got)
	}
}

func TestIsRule(t *testing.T) {
	for s, want := range map[string]bool{
		"──────────────────────": true,
		"  ╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌":  true,
		"── title ─────────────": false,
		"───": false,
	} {
		if got := IsRule(s); got != want {
			t.Errorf("IsRule(%q) = %v", s, got)
		}
	}
}
