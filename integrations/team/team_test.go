package team

import "testing"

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
