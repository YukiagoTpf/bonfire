package protocol

import "unicode/utf8"

// Task emoji (docs/protocol.md §5.2).

// maxEmoji bounds an emoji in bytes: the longest sequences (couples with
// two skin tones) take about 35.
const maxEmoji = 64

const (
	zwj       = 0x200D
	vs15      = 0xFE0E
	vs16      = 0xFE0F
	keycap    = 0x20E3
	cancelTag = 0xE007F
)

// pictographs approximates Unicode's Extended_Pictographic: the code
// points an emoji starts with. Regional indicators and keycap bases are
// checked apart.
var pictographs = [][2]rune{
	{0x00A9, 0x00A9}, {0x00AE, 0x00AE}, {0x203C, 0x203C}, {0x2049, 0x2049},
	{0x2122, 0x2122}, {0x2139, 0x2139}, {0x2194, 0x2199}, {0x21A9, 0x21AA},
	{0x231A, 0x231B}, {0x2328, 0x2328}, {0x2388, 0x2388}, {0x23CF, 0x23CF},
	{0x23E9, 0x23F3}, {0x23F8, 0x23FA}, {0x24C2, 0x24C2}, {0x25AA, 0x25AB},
	{0x25B6, 0x25B6}, {0x25C0, 0x25C0}, {0x25FB, 0x25FE}, {0x2600, 0x27BF},
	{0x2934, 0x2935}, {0x2B05, 0x2B07}, {0x2B1B, 0x2B1C}, {0x2B50, 0x2B50},
	{0x2B55, 0x2B55}, {0x3030, 0x3030}, {0x303D, 0x303D}, {0x3297, 0x3297},
	{0x3299, 0x3299}, {0x1F000, 0x1F1E5}, {0x1F200, 0x1FAFF}, {0x1FC00, 0x1FFFD},
}

func isPictograph(r rune) bool {
	for _, p := range pictographs {
		if r < p[0] {
			return false
		}
		if r <= p[1] {
			return true
		}
	}
	return false
}

func isRegional(r rune) bool { return r >= 0x1F1E6 && r <= 0x1F1FF }
func isSkinTone(r rune) bool { return r >= 0x1F3FB && r <= 0x1F3FF }
func isTag(r rune) bool      { return r >= 0xE0020 && r <= 0xE007E }

func isKeycapBase(r rune) bool { return r == '#' || r == '*' || (r >= '0' && r <= '9') }

// ValidEmoji reports whether s is one emoji, as a phone shows it in one
// cell: a pictograph with maybe a presentation selector and a skin tone,
// several of them joined by ZWJ (👩‍💻), a flag (two regional indicators,
// or a tag sequence such as Scotland's), or a keycap (#️⃣). Words,
// letters and two emoji side by side are not.
func ValidEmoji(s string) bool {
	if s == "" || len(s) > maxEmoji || !utf8.ValidString(s) {
		return false
	}
	rs := []rune(s)
	switch {
	case isRegional(rs[0]):
		return len(rs) == 2 && isRegional(rs[1])
	case isKeycapBase(rs[0]):
		rest := rs[1:]
		if len(rest) > 0 && rest[0] == vs16 {
			rest = rest[1:]
		}
		return len(rest) == 1 && rest[0] == keycap
	}
	for i := 0; ; {
		// One element: a pictograph, its selectors and skin tone, its tags.
		if i >= len(rs) || !isPictograph(rs[i]) {
			return false
		}
		i++
		for i < len(rs) && (rs[i] == vs15 || rs[i] == vs16 || isSkinTone(rs[i])) {
			i++
		}
		if i < len(rs) && isTag(rs[i]) {
			for i < len(rs) && isTag(rs[i]) {
				i++
			}
			if i >= len(rs) || rs[i] != cancelTag {
				return false
			}
			i++
		}
		if i == len(rs) {
			return true
		}
		if rs[i] != zwj {
			return false
		}
		i++
	}
}
