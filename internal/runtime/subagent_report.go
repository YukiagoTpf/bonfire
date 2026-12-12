package runtime

import (
	"strings"
	"unicode"
)

// MaxToolOutputBytes is the adapter cap for retained tool output.
const MaxToolOutputBytes = 256 << 10

// SubagentReportPreview returns the first paragraph, capped at 600 Unicode
// characters. An overlong paragraph ends at the last line or sentence boundary
// within the limit, if one exists.
func SubagentReportPreview(report string) string {
	const limit = 600
	length := len(report)
	report = strings.TrimSpace(report)
	boundary := 0
	var previous rune
	count := 0
	for i, r := range report {
		if r == '\n' {
			if rest := strings.TrimLeft(report[i+1:], " \t\r"); strings.HasPrefix(rest, "\n") {
				return strings.Clone(strings.TrimSpace(report[:i]))
			}
			boundary = i
		}
		if strings.ContainsRune("。！？", previous) || unicode.IsSpace(r) && strings.ContainsRune(".!?", previous) {
			boundary = i
		}
		if count == limit {
			if boundary > 0 {
				i = boundary
			}
			return strings.Clone(strings.TrimSpace(report[:i]))
		}
		previous = r
		count++
	}
	if len(report) < length {
		return strings.Clone(report)
	}
	return report
}
