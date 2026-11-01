package codex

import (
	"strings"
	"testing"
)

func TestLiveText(t *testing.T) {
	a := &Adapter{}
	if got := a.LiveText(mustRead(t, "live_working"), ""); got != "" {
		t.Fatalf("working, nothing written yet: %q", got)
	}
	head := a.LiveText(mustRead(t, "live_writing"), "")
	if !strings.HasPrefix(head, "In old stories, a campfire is rarely just a source of heat.") || strings.Contains(head, "\n  ") {
		t.Fatalf("writing: %q", head)
	}
	if strings.Contains(head, "uncertain world. Beyond") && strings.Contains(head, "world.\nBeyond") {
		t.Fatalf("wrapped lines kept apart: %q", head)
	}
	long := a.LiveText(mustRead(t, "live_writing_long"), "")
	if !strings.HasPrefix(long, head[:60]) || len(long) <= len(head) || !strings.Contains(long, "speak.") {
		t.Fatalf("longer: %q", long)
	}
	// Taller than the screen: what is left continues what was read.
	lines := strings.Split(mustRead(t, "live_writing_long"), "\n")
	for i, l := range lines {
		if strings.Contains(l, "In old stories") {
			lines = lines[i+3:] // the head and two lines scrolled off
			break
		}
	}
	cut := strings.Join(lines, "\n")
	if got := a.LiveText(cut, ""); got != "" {
		t.Fatalf("headless without anything before: %q", got)
	}
	if got := a.LiveText(cut, long); got != long {
		t.Fatalf("headless after the whole: %q", got)
	}
	if got := a.LiveText(mustRead(t, "live_done"), head); got != "" {
		t.Fatalf("the turn is over: %q", got)
	}
	if got := a.LiveText(mustRead(t, "permissions_set"), ""); got != "" {
		t.Fatalf("idle, a note last: %q", got)
	}
}

// A web search's line ("• Searched the web for …") is not the answer; the
// answer under it is.
func TestLiveTextAfterSearch(t *testing.T) {
	got := (&Adapter{}).LiveText(upTo(t, mustRead(t, "live_searched"), "Searched the web"), "")
	if got != "" {
		t.Fatalf("the search read as the answer: %q", got)
	}
	got = (&Adapter{}).LiveText(mustRead(t, "live_searched"), "")
	if !strings.HasPrefix(got, "The Golden Gate Bridge opened in 1937.") {
		t.Fatalf("answer: %q", got)
	}
}
