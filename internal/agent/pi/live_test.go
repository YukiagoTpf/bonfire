package pi

import (
	"os"
	"strings"
	"testing"
)

func TestLiveText(t *testing.T) {
	read := func(name string) string {
		b, err := os.ReadFile("testdata/screens/" + name + ".ansi.txt")
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	a := &Adapter{}
	got := a.LiveText(read("live_writing"), "")
	if !strings.HasPrefix(got, "Campfires in old stories are never just scenery. They are the one place") ||
		!strings.Contains(got, "merely passed.\n\nThe fire also made listening") || !strings.HasSuffix(got, "which is") ||
		strings.Contains(got, "Write about 350 words") {
		t.Fatalf("writing: %q", got)
	}
	// Taller than the screen: the prompt scrolled off, what is left
	// continues what was read.
	lines := strings.Split(read("live_writing"), "\n")
	for i, l := range lines {
		if strings.Contains(l, "Campfires in old stories") {
			lines = lines[i+2:]
			break
		}
	}
	cut := strings.Join(lines, "\n")
	if a.LiveText(cut, "") != "" || a.LiveText(cut, got) != got {
		t.Fatalf("headless: %q", a.LiveText(cut, got))
	}
}

// Thinking, in italics, is not the answer.
func TestLiveTextThinking(t *testing.T) {
	b, err := os.ReadFile("testdata/screens/live_thinking.ansi.txt")
	if err != nil {
		t.Fatal(err)
	}
	if got := (&Adapter{}).LiveText(string(b), ""); got != "" {
		t.Fatalf("thinking read as the answer: %q", got)
	}
}
