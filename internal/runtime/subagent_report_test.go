package runtime

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSubagentReportPreview(t *testing.T) {
	for _, tc := range []struct{ name, input, want string }{
		{"first paragraph", "\n Finished the work.\r\n \r\nMore detail", "Finished the work."},
		{"short paragraph", "Line one.\nLine two.", "Line one.\nLine two."},
		{"line boundary", "Line one\n" + strings.Repeat("长", 605), "Line one"},
		{"sentence boundary", "Finished. " + strings.Repeat("x", 700), "Finished."},
		{"Chinese sentence", "已完成。" + strings.Repeat("长", 700), "已完成。"},
		{"rune limit", strings.Repeat("长", 700), strings.Repeat("长", 600)},
		{"multibyte boundary", strings.Repeat("长", 599) + "。后续", strings.Repeat("长", 599) + "。"},
		{"blank", " \n\t ", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := SubagentReportPreview(tc.input)
			if got != tc.want || !utf8.ValidString(got) || utf8.RuneCountInString(got) > 600 {
				t.Errorf("preview has %d characters, want %d", utf8.RuneCountInString(got), utf8.RuneCountInString(tc.want))
			}
			if SubagentReportPreview(got) != got {
				t.Error("preview changed when clipped again")
			}
		})
	}
}
