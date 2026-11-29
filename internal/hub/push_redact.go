package hub

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	redactMask = "•••"
	// redactInputLimit bounds regex work on agent- or caller-supplied push
	// text. It leaves ample headroom past pushText (200 runes) so a secret
	// that begins before the clip boundary and extends past it is redacted
	// completely before clip runs, rather than being truncated mid-token.
	redactInputLimit = 4096
)

const secretKeySuffix = `(?:token|secret|password|passwd|pwd|api[_-]?key|access[_-]key|private[_-]key|client[_-]secret)`

var (
	reAuthHeader = regexp.MustCompile(`(?i)(?:^|[^A-Za-z0-9_-])(Proxy-Authorization|Authorization|X-Api-Key|X-Auth-Token|Set-Cookie|Cookie)(["']?)[ \t]*:[ \t]*`)
	reURLUser    = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://[^:/?#\s"'@]*):([^/?#\s"'@]+)@`)
	rePEMHeader  = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----`)
	reKeyValue   = regexp.MustCompile(`(?i)(?:^|[^A-Za-z0-9_.-])(?:([A-Za-z0-9_.-]*` + secretKeySuffix + `)(["']?)[ \t]*[:=][ \t]*|(--?[A-Za-z0-9_-]*` + secretKeySuffix + `)([ \t]+))`)
	reUserFlag   = regexp.MustCompile(`(?i)(?:^|[^A-Za-z0-9_.-])(?:-u|--user)(?:[ \t]*=[ \t]*|[ \t]+)`)
	reAuthWord   = regexp.MustCompile(`(?i)(?:^|[^A-Za-z0-9_-])(Bearer|Basic|Bonfire|token)([ \t]+)`)
	reTokenShape = regexp.MustCompile(
		`(?:^|[^A-Za-z0-9_-])(` +
			`(?:gh[pousr]|github_pat)_[A-Za-z0-9_]{20,}` +
			`|(?:sk|rk)_(?:live|test)_[A-Za-z0-9]{12,}` +
			`|sk-[A-Za-z0-9_-]{20,}` +
			`|xox[abpr]-[A-Za-z0-9_-]{8,}` +
			`|(?:AKIA|ASIA)[0-9A-Z]{16}` +
			`|AIza[0-9A-Za-z_-]{35}` +
			`|glpat-[A-Za-z0-9_-]{20,}` +
			`|eyJ[A-Za-z0-9_-]+\.eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+` +
			`)`,
	)
)

// redactSecrets replaces secret values in push text with ••• while keeping
// keys and non-secret context intact.
func redactSecrets(s string) string {
	if s == "" {
		return ""
	}
	s = capRedactInput(s)
	s = redactHeaders(s)
	s = redactURLUserinfo(s)
	s = redactPEMBlocks(s)
	s = redactUserFlags(s)
	s = redactKeyValues(s)
	s = redactAuthKeywords(s)
	s = redactTokenShapes(s)
	return s
}

func capRedactInput(s string) string {
	if len(s) <= redactInputLimit {
		return s
	}
	n := redactInputLimit
	for i := 0; i < 3 && n > 0 && !utf8.RuneStart(s[n]); i++ {
		n--
	}
	return s[:n]
}

func writeMasked(b *strings.Builder, s string, last, start int, repl string, closingQuote byte, end int) int {
	if b.Len() == 0 {
		b.Grow(len(s))
	}
	b.WriteString(s[last:start])
	b.WriteString(repl)
	if closingQuote != 0 && end < len(s) && s[end] == closingQuote {
		b.WriteByte(closingQuote)
		return end + 1
	}
	return end
}

// redactHeaders masks HTTP auth and cookie header values up to the closing
// quote or end of line, preserving the scheme on Authorization headers.
func redactHeaders(s string) string {
	var b strings.Builder
	pos, last := 0, 0
	for pos < len(s) {
		loc := reAuthHeader.FindStringSubmatchIndex(s[pos:])
		if loc == nil {
			break
		}
		nameStart, nameEnd := pos+loc[2], pos+loc[3]
		keyQuote := pos+loc[5] > pos+loc[4]
		valStart := pos + loc[1]
		if valStart >= len(s) || s[valStart] == '\r' || s[valStart] == '\n' {
			pos = valStart
			continue
		}

		header := strings.ToLower(s[nameStart:nameEnd])
		keepScheme := header == "authorization" || header == "proxy-authorization"

		var outerQuote byte
		if !keyQuote && nameStart > 0 && (s[nameStart-1] == '"' || s[nameStart-1] == '\'') {
			outerQuote = s[nameStart-1]
		}

		innerStart, innerEnd, nextPos, quoteVal := extractHeaderSpan(s, valStart, keyQuote, outerQuote)
		raw := s[innerStart:innerEnd]
		if strings.TrimSpace(raw) == "" {
			pos = nextPos
			continue
		}

		repl := redactMask
		if keepScheme {
			repl = maskAuthHeaderValue(raw)
		}
		last = writeMasked(&b, s, last, innerStart, repl, quoteVal, innerEnd)
		pos = nextPos
	}
	if b.Len() == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

func extractHeaderSpan(s string, valStart int, keyQuote bool, outerQuote byte) (innerStart, innerEnd, nextPos int, quoteVal byte) {
	if outerQuote != 0 {
		end := scanToQuoteOrEOL(s, valStart, outerQuote)
		return valStart, end, end, 0
	}
	if keyQuote && (s[valStart] == '"' || s[valStart] == '\'') {
		q := s[valStart]
		end := scanToQuoteOrEOL(s, valStart+1, q)
		next := end
		if end < len(s) && s[end] == q {
			next = end + 1
		}
		return valStart + 1, end, next, q
	}
	end := valStart
	for end < len(s) && s[end] != '\r' && s[end] != '\n' {
		if keyQuote && (s[end] == ',' || s[end] == '}' || s[end] == ']') {
			break
		}
		end++
	}
	return valStart, end, end, 0
}

func maskAuthHeaderValue(raw string) string {
	trimmed := strings.TrimLeft(raw, " \t")
	lead := len(raw) - len(trimmed)
	for i := 0; i < len(trimmed); i++ {
		c := trimmed[i]
		if c == ' ' || c == '\t' {
			if !isAllowedAuthScheme(trimmed[:i]) {
				return redactMask
			}
			j := i
			for j < len(trimmed) && (trimmed[j] == ' ' || trimmed[j] == '\t') {
				j++
			}
			if j < len(trimmed) {
				return raw[:lead+j] + redactMask
			}
			break
		}
		if !isSchemeChar(c) {
			break
		}
	}
	return redactMask
}

func isAllowedAuthScheme(s string) bool {
	switch strings.ToLower(s) {
	case "bearer", "basic", "bonfire", "digest", "token", "apikey", "api-key",
		"oauth", "bot", "negotiate", "ntlm", "hoba", "mutual",
		"aws4-hmac-sha256", "scram-sha-256", "scram-sha-1":
		return true
	}
	return false
}

func isSchemeChar(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-'
}

func redactURLUserinfo(s string) string {
	return reURLUser.ReplaceAllString(s, `${1}:`+redactMask+`@`)
}

// redactPEMBlocks masks complete PEM/PGP private key blocks, and falls back
// to masking trailing header/base64 lines when a pasted key is truncated
// before its closing footer.
func redactPEMBlocks(s string) string {
	var b strings.Builder
	pos, last := 0, 0
	for pos < len(s) {
		loc := rePEMHeader.FindStringIndex(s[pos:])
		if loc == nil {
			break
		}
		start, afterHdr := pos+loc[0], pos+loc[1]
		endTag := "-----END " + s[start+len("-----BEGIN "):afterHdr]
		var end int
		if rel := strings.Index(s[afterHdr:], endTag); rel >= 0 {
			end = afterHdr + rel + len(endTag)
		} else {
			end = scanTruncatedPEMEnd(s, afterHdr)
		}
		last = writeMasked(&b, s, last, start, redactMask, 0, end)
		pos = end
	}
	if b.Len() == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

func scanTruncatedPEMEnd(s string, afterHdr int) int {
	end := afterHdr
	i := afterHdr
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	if i < len(s) && s[i] != '\r' && s[i] != '\n' {
		// Same-line flattened base64 tokens after header.
		for i < len(s) && s[i] != '\r' && s[i] != '\n' {
			tokStart := i
			for i < len(s) && !isSpace(s[i]) {
				i++
			}
			if !isPEMBodyToken(s[tokStart:i]) {
				break
			}
			end = i
			for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
				i++
			}
		}
		return end
	}
	for i < len(s) {
		for i < len(s) && (s[i] == '\r' || s[i] == '\n') {
			i++
		}
		if i >= len(s) {
			break
		}
		lineEnd := i
		for lineEnd < len(s) && s[lineEnd] != '\r' && s[lineEnd] != '\n' {
			lineEnd++
		}
		line := strings.TrimSpace(s[i:lineEnd])
		if line == "" {
			i = lineEnd
			continue
		}
		if !isPEMMetaLine(line) && !isPEMBodyToken(line) {
			break
		}
		end = lineEnd
		i = lineEnd
	}
	return end
}

func isPEMMetaLine(line string) bool {
	return strings.HasPrefix(line, "Proc-Type:") ||
		strings.HasPrefix(line, "DEK-Info:") ||
		strings.HasPrefix(line, "Version:") ||
		strings.HasPrefix(line, "Comment:") ||
		strings.HasPrefix(line, "Hash:")
}

func isPEMBodyToken(tok string) bool {
	if len(tok) < 4 {
		return false
	}
	hasAlphaNum := false
	for i := 0; i < len(tok); i++ {
		c := tok[i]
		switch {
		case (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9'):
			hasAlphaNum = true
		case c == '+' || c == '/' || c == '=':
		default:
			return false
		}
	}
	return hasAlphaNum
}

// redactUserFlags masks passwords in `-u user:pass` / `--user user:pass` flags
// while leaving bare usernames like `sudo -u firelink` intact.
func redactUserFlags(s string) string {
	var b strings.Builder
	pos, last := 0, 0
	for pos < len(s) {
		loc := reUserFlag.FindStringSubmatchIndex(s[pos:])
		if loc == nil {
			break
		}
		valStart := pos + loc[1]
		if valStart >= len(s) || s[valStart] == '\r' || s[valStart] == '\n' {
			pos = valStart
			continue
		}
		if s[valStart] == '"' || s[valStart] == '\'' {
			innerStart, innerEnd, nextPos, quoteVal := extractValueSpan(s, valStart)
			inner := s[innerStart:innerEnd]
			colon := strings.IndexByte(inner, ':')
			if colon < 0 || colon+1 >= len(inner) || inner[colon+1:] == redactMask {
				pos = nextPos
				continue
			}
			last = writeMasked(&b, s, last, innerStart+colon+1, redactMask, quoteVal, innerEnd)
			pos = nextPos
			continue
		}
		colon := -1
		scanEnd := valStart
		for scanEnd < len(s) && !isSpace(s[scanEnd]) && s[scanEnd] != '"' && s[scanEnd] != '\'' {
			if s[scanEnd] == ':' {
				colon = scanEnd
				break
			}
			scanEnd++
		}
		if colon < 0 || colon+1 >= len(s) || isSpace(s[colon+1]) {
			pos = scanEnd
			if pos == valStart {
				pos++
			}
			continue
		}
		innerStart, innerEnd, nextPos, quoteVal := extractValueSpan(s, colon+1)
		val := s[innerStart:innerEnd]
		if val == "" || val == redactMask {
			pos = nextPos
			continue
		}
		last = writeMasked(&b, s, last, innerStart, redactMask, quoteVal, innerEnd)
		pos = nextPos
	}
	if b.Len() == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

func redactKeyValues(s string) string {
	var b strings.Builder
	pos, last := 0, 0
	for pos < len(s) {
		loc := reKeyValue.FindStringSubmatchIndex(s[pos:])
		if loc == nil {
			break
		}
		var keyStart int
		var keyQuote byte
		spaceFlag := false
		if loc[2] >= 0 {
			keyStart = pos + loc[2]
			if loc[5] > loc[4] {
				keyQuote = s[pos+loc[4]]
			}
		} else {
			keyStart = pos + loc[6]
			spaceFlag = true
		}
		valStart := pos + loc[1]
		if keyQuote != 0 && (keyStart == 0 || s[keyStart-1] != keyQuote) {
			pos = valStart
			continue
		}
		if valStart >= len(s) || s[valStart] == '\r' || s[valStart] == '\n' {
			pos = valStart
			continue
		}

		innerStart, innerEnd, nextPos, quoteVal := extractValueSpan(s, valStart)
		val := s[innerStart:innerEnd]
		if val == "" || val == redactMask || strings.HasPrefix(val, redactMask+"@") {
			pos = nextPos
			continue
		}
		if spaceFlag && quoteVal == 0 && strings.HasPrefix(val, "--") {
			// Next token is another CLI flag rather than this flag's value.
			pos = valStart
			continue
		}

		last = writeMasked(&b, s, last, innerStart, redactMask, quoteVal, innerEnd)
		pos = nextPos
	}
	if b.Len() == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// redactAuthKeywords masks standalone Bearer, Basic, and token values.
// To avoid breaking ordinary prose like "token bucket", unkeyed `token <value>`
// is only redacted when <value> is at least 16 runes long or contains both a
// letter and a digit.
func redactAuthKeywords(s string) string {
	var b strings.Builder
	pos, last := 0, 0
	for pos < len(s) {
		loc := reAuthWord.FindStringSubmatchIndex(s[pos:])
		if loc == nil {
			break
		}
		kw := strings.ToLower(s[pos+loc[2] : pos+loc[3]])
		wsStart := pos + loc[4]
		valStart := pos + loc[1]
		if valStart >= len(s) || s[valStart] == '\r' || s[valStart] == '\n' {
			pos = valStart
			continue
		}
		if s[valStart] == '=' || s[valStart] == ':' {
			pos = wsStart
			continue
		}

		innerStart, innerEnd, nextPos, quoteVal := extractValueSpan(s, valStart)
		val := s[innerStart:innerEnd]
		if val == "" || val == redactMask || !shouldRedactAuthKeyword(kw, val, quoteVal != 0) {
			// Resume at the whitespace before val so a skipped word such as
			// "token" in "bearer token abc123" can still act as the next keyword.
			pos = wsStart
			continue
		}

		last = writeMasked(&b, s, last, innerStart, redactMask, quoteVal, innerEnd)
		pos = nextPos
	}
	if b.Len() == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

func shouldRedactAuthKeyword(kw, val string, quoted bool) bool {
	switch kw {
	case "token", "bonfire":
		return isTokenValue(val)
	case "basic":
		if quoted || utf8.RuneCountInString(val) >= 16 || hasLetterAndDigit(val) {
			return true
		}
		if strings.ContainsAny(val, ":=+/_") {
			return true
		}
		return hasMixedInternalCase(val)
	case "bearer":
		if quoted || hasLetterAndDigit(val) {
			return true
		}
		switch strings.ToLower(val) {
		case "of", "to", "for", "in", "on", "is", "are", "and", "or", "the", "a", "an",
			"token", "tokens", "auth", "header", "scheme":
			return false
		}
		return utf8.RuneCountInString(val) >= 2
	}
	return false
}

func isTokenValue(v string) bool {
	return utf8.RuneCountInString(v) >= 16 || hasLetterAndDigit(v)
}

func hasLetterAndDigit(s string) bool {
	var hasLetter, hasDigit bool
	for _, r := range s {
		if unicode.IsLetter(r) {
			hasLetter = true
		} else if unicode.IsDigit(r) {
			hasDigit = true
		}
		if hasLetter && hasDigit {
			return true
		}
	}
	return false
}

func hasMixedInternalCase(s string) bool {
	var hasLower, hasInternalUpper bool
	for i, r := range s {
		if unicode.IsLower(r) {
			hasLower = true
		} else if i > 0 && unicode.IsUpper(r) {
			hasInternalUpper = true
		}
		if hasLower && hasInternalUpper {
			return true
		}
	}
	return false
}

func redactTokenShapes(s string) string {
	var b strings.Builder
	pos, last := 0, 0
	for pos < len(s) {
		loc := reTokenShape.FindStringSubmatchIndex(s[pos:])
		if loc == nil {
			break
		}
		tokStart, tokEnd := pos+loc[2], pos+loc[3]
		tok := s[tokStart:tokEnd]
		if (strings.HasPrefix(tok, "AKIA") || strings.HasPrefix(tok, "ASIA")) && tokEnd < len(s) && isASCIIWord(s[tokEnd]) {
			pos = tokEnd
			continue
		}
		last = writeMasked(&b, s, last, tokStart, redactMask, 0, tokEnd)
		pos = tokEnd
	}
	if b.Len() == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

func extractValueSpan(s string, valStart int) (innerStart, innerEnd, nextPos int, quoteVal byte) {
	if s[valStart] == '"' || s[valStart] == '\'' {
		q := s[valStart]
		end := scanToQuoteOrEOL(s, valStart+1, q)
		next := end
		if end < len(s) && s[end] == q {
			next = end + 1
		}
		return valStart + 1, end, next, q
	}
	end := valStart
	for end < len(s) && !isSpace(s[end]) && s[end] != '"' && s[end] != '\'' {
		end++
	}
	for end > valStart && isTrailingPunct(s[end-1]) {
		end--
	}
	return valStart, end, end, 0
}

func isTrailingPunct(c byte) bool {
	return c == '.' || c == ',' || c == ';' || c == '?' || c == ')' || c == ']' || c == '}'
}

func scanToQuoteOrEOL(s string, start int, quote byte) int {
	for i := start; i < len(s); i++ {
		c := s[i]
		if c == quote || c == '\r' || c == '\n' {
			return i
		}
		if quote == '"' && c == '\\' && i+1 < len(s) && s[i+1] != '\r' && s[i+1] != '\n' {
			i++
		}
	}
	return len(s)
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n'
}

func isASCIIWord(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_'
}
