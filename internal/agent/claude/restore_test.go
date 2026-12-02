package claude

import (
	"os"
	"strings"
	"testing"
)

func TestRestoredPrompt(t *testing.T) {
	const single = "ICAP-EARLY: Count from 1 to 500, one number per line, then write a 300-word story. No tools."
	const first = "ICAP-MULTI-FIRST: Count from 1 to 500, one number per line."
	const second = "ICAP-MULTI-SECOND: Then write a 300-word story. No tools."
	multi := first + "\n" + second
	long := strings.Repeat("a long prompt line\n", 39) + "last line"
	ad := &Adapter{}
	for _, tt := range []struct {
		name, fixture, draft string
		typed                []string
		want                 string
	}{
		{"single", "interrupt_restored", single, []string{"older", single}, single},
		{"wrapped", "interrupt_restored", single, []string{strings.Replace(single, "300-word", "300-\nword", 1)}, strings.Replace(single, "300-word", "300-\nword", 1)},
		{"multiline", "interrupt_restored_multiline", multi, []string{multi}, multi},
		{"queued", "interrupt_restored_multiline", multi, []string{"older", first, second}, multi},
		{"paste token", "interrupt_restored_long", "[Pasted text #2 +39 lines]", []string{long}, long},
		{"wrong line count", "interrupt_restored_long", "[Pasted text #2 +39 lines]", []string{long + "\nextra"}, ""},
		{"no history", "interrupt_restored", single, nil, ""},
		{"edited", "interrupt_restored", single, []string{single + " extra"}, ""},
		{"older", "interrupt_restored", single, []string{single, "newer"}, ""},
		{"empty", "interrupt_empty", "", []string{single}, ""},
		{"suggestion", "idle_suggestion", "", []string{single}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			data, err := os.ReadFile("testdata/screens/" + tt.fixture + ".ansi.txt")
			if err != nil {
				t.Fatal(err)
			}
			st := ad.ParseScreen(string(data))
			if st.Dialog != nil || !st.InputVisible || st.Draft != tt.draft {
				t.Fatalf("screen = %+v, want draft %q", st, tt.draft)
			}
			if tt.name == "suggestion" {
				if st.Suggestion == "" {
					t.Fatal("fixture has no suggestion")
				}
				tt.typed = []string{st.Suggestion}
			}
			restorer, ok := any(ad).(interface {
				RestoredPrompt(string, []string) (string, bool)
			})
			if !ok {
				t.Fatal("Claude cannot recognize its restored prompt")
			}
			if got, ok := restorer.RestoredPrompt(st.Draft, tt.typed); got != tt.want || ok != (tt.want != "") {
				t.Fatalf("restore = %q, %v, want %q", got, ok, tt.want)
			}
		})
	}
}
