package stall

import (
	"crypto/sha256"
	"regexp"
	"strings"
	"unicode"

	"github.com/YukiagoTpf/bonfire/internal/screen"
)

const (
	maxScreenBytes = 64 << 10
	claudeSpinners = "✻✶✽✢✳✴"
	dotSpinners    = "⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏"
)

// Match status rows, keeping adjacent output and prompts containing key hints.
var statusRow = regexp.MustCompile(
	`^(?:[` + claudeSpinners + `·*] +(?:\S+|Running \S+ hook)…(?:\s|$)` + // Claude spinner
		`|[•◦] [^(]+\([^)]*[•·] esc to interrupt\)` + // Codex, sometimes followed by background tasks
		`|─+ [` + dotSpinners + `] Working ─+` + // Pi editor border
		`|(?:Elapsed|Runtime:) +[0-9][0-9.hms: ]*$)`) // tool timer

// Usage footers switch from e.g. 999 to 1.0k and realign the model name.
var usageNumber = regexp.MustCompile(`[0-9]+(?:[.,][0-9]+)*(?:[kKM]\b)?`)

// Fingerprint compares the most recent screen text, ignoring animation and counters.
func Fingerprint(text string) [sha256.Size]byte {
	if len(text) > maxScreenBytes {
		text = strings.TrimRight(text[len(text)-maxScreenBytes:], "\r\n")
		// A changing timer can shift the cutoff inside an unchanged row.
		// Keep complete rows, or the suffix itself for a single long row.
		if _, rows, ok := strings.Cut(text, "\n"); ok {
			text = rows
		}
	}
	var normalized strings.Builder
	for _, row := range screen.Parse(text) {
		line := row.Text()
		trimmed := strings.TrimSpace(line)
		if statusRow.MatchString(trimmed) {
			continue
		}
		tokenCounts := strings.HasPrefix(trimmed, "↑") && strings.Contains(trimmed, " ↓")
		contextUsage := strings.Contains(trimmed, " ctx ") && strings.Contains(trimmed, "%")
		if tokenCounts || contextUsage {
			line = strings.Join(strings.Fields(usageNumber.ReplaceAllString(trimmed, "")), " ")
		}
		line = strings.Map(func(r rune) rune {
			if unicode.IsDigit(r) || strings.ContainsRune(claudeSpinners+dotSpinners, r) {
				return -1
			}
			return r
		}, line)
		normalized.WriteString(strings.TrimRightFunc(line, unicode.IsSpace))
		normalized.WriteByte('\n')
	}
	return sha256.Sum256([]byte(strings.TrimRight(normalized.String(), "\n")))
}
