package protocol

import (
	"encoding/hex"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxFileName is the longest file name kept, in bytes.
const maxFileName = 120

// ValidBlobID tells a blob id: 32 lowercase hex digits, the start of the
// content's SHA-256 (docs/protocol.md §3.4).
func ValidBlobID(id string) bool {
	if len(id) != 32 || strings.ToLower(id) != id {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

// CleanFileName keeps a file name from a phone safe on any machine and
// easy to paste: no directories, no control characters, spaces or
// characters Windows refuses, not too long.
func CleanFileName(name string) string {
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	name = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return '_'
		case unicode.IsControl(r) || strings.ContainsRune(`<>:"/\|?*`, r):
			return '_'
		}
		return r
	}, name)
	name = strings.Trim(name, "._")
	if name == "" {
		return "file"
	}
	if len(name) > maxFileName {
		ext := path.Ext(name)
		if len(ext) > 16 {
			ext = ""
		}
		cut := maxFileName - len(ext)
		for cut > 0 && !utf8.RuneStart(name[cut]) {
			cut--
		}
		name = name[:cut] + ext
	}
	return name
}
