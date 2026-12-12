package team

import (
	"os"
	"testing"
)

func TestStripGuideKeepsUserText(t *testing.T) {
	const sep = "\n\n---\n\n"
	const prompt = "Check the parser" + sep + "Keep this separator"
	for _, guide := range []string{Keeper, Leader, FireKeeper, priorKeeper, priorLeader, legacyKeeper, legacyLeader} {
		if got := StripGuide(guide+sep+prompt, sep); got != prompt {
			t.Errorf("got %q, want the original prompt", got)
		}
		if got := StripGuide(guide, sep); got != guide {
			t.Error("stripped text with no separator")
		}
	}
}

func TestStripGuideBeforeToolManuals(t *testing.T) {
	const sep = "\n\n---\n\n"
	const prompt = "Check the parser"
	for _, name := range []string{"keeper", "leader", "fire_keeper"} {
		t.Run(name, func(t *testing.T) {
			guide, err := os.ReadFile("legacy/before-tool-manuals/" + name + ".md")
			if err != nil {
				t.Fatal(err)
			}
			if got := StripGuide(string(guide)+sep+prompt, sep); got != prompt {
				t.Error("old guide leaked into the user prompt")
			}
		})
	}
}
