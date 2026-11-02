package claude

import (
	"os"
	"testing"
)

func TestRewindScreens(t *testing.T) {
	a := &Adapter{}
	read := func(name string) string {
		b, err := os.ReadFile("testdata/screens/" + name + ".text.txt")
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	// The list, two up from "(current)". The same message shows above in
	// the conversation; only the list counts.
	list := read("rewind_list")
	sel, ok := a.RewindSelected(list)
	if !ok || sel != "Append a line beta to notes.txt. Then reply ok." {
		t.Fatalf("selected %q %v", sel, ok)
	}
	if _, _, ok := a.RewindChoice(list, true); ok {
		t.Fatal("the list is no confirmation")
	}
	if !a.RewindMatches(sel, "Append a line beta to notes.txt. Then reply ok.\n(and more)") || a.RewindMatches(sel, "Append a line") {
		t.Fatal("matching")
	}
	if !a.RewindMatches("Run this exact Bash command in the…", "Run this exact Bash command in the foreground") {
		t.Fatal("a cut entry")
	}

	// The confirmation, with the code changed since: both, or only the
	// conversation.
	confirm := read("rewind_confirm")
	if _, ok := a.RewindSelected(confirm); ok {
		t.Fatal("the confirmation is no list")
	}
	if move, code, ok := a.RewindChoice(confirm, true); !ok || move != 0 || !code {
		t.Fatalf("with code: %d %v %v", move, code, ok)
	}
	if move, code, ok := a.RewindChoice(confirm, false); !ok || move != 1 || code {
		t.Fatalf("conversation only: %d %v %v", move, code, ok)
	}
	if _, ok := a.RewindSelected(read("idle_fresh")); ok {
		t.Fatal("idle screen")
	}
}
