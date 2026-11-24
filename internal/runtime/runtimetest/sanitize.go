package runtimetest

import (
	"bufio"
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Finding describes one suspected personal-info or secret leak in a fixture file.
type Finding struct {
	File    string
	Line    int
	Rule    string
	Snippet string
}

type sanitizeRule struct {
	name  string
	re    *regexp.Regexp
	allow func(match string) bool
}

var sanitizeRules = []sanitizeRule{
	{
		name: "macos_user_path",
		re:   regexp.MustCompile(`/Users/([\p{L}\p{N}._-]+)`),
		allow: func(m string) bool {
			return isPlaceholderUser(strings.TrimPrefix(m, "/Users/"))
		},
	},
	{
		name: "linux_home_path",
		re:   regexp.MustCompile(`/home/([\p{L}\p{N}._-]+)`),
		allow: func(m string) bool {
			return isPlaceholderUser(strings.TrimPrefix(m, "/home/"))
		},
	},
	{
		name: "windows_user_path",
		re:   regexp.MustCompile(`(?i)[A-Z]:\\+Users\\+([\p{L}\p{N}._-]+)`),
		allow: func(m string) bool {
			parts := strings.Split(strings.ReplaceAll(m, "\\\\", "\\"), "\\")
			return len(parts) > 0 && isPlaceholderUser(parts[len(parts)-1])
		},
	},
	{
		name: "claude_encoded_user_path",
		re:   regexp.MustCompile(`(?:^|[^A-Za-z0-9])-(?:Users|home)-([\p{L}\p{N}._]+)`),
		allow: func(m string) bool {
			s := m
			if idx := strings.Index(s, "-Users-"); idx >= 0 {
				s = s[idx+len("-Users-"):]
			} else if idx := strings.Index(s, "-home-"); idx >= 0 {
				s = s[idx+len("-home-"):]
			}
			return isPlaceholderUser(s)
		},
	},
	{
		name: "email_address",
		re:   regexp.MustCompile(`[A-Za-z0-9._%+-]+@([A-Za-z0-9.-]+\.[A-Za-z]{2,})`),
		allow: func(m string) bool {
			local, domain, ok := strings.Cut(strings.ToLower(m), "@")
			if !ok {
				return false
			}
			if local == "git" && (domain == "github.com" || domain == "gitlab.com" || domain == "bitbucket.org") {
				return true
			}
			if local == "noreply" || local == "no-reply" {
				return true
			}
			switch domain {
			case "example.com", "example.org", "example.net", "test.invalid", "localhost.localdomain":
				return true
			}
			return strings.HasSuffix(domain, ".example.com") || strings.HasSuffix(domain, ".example")
		},
	},
	{
		name: "api_key_or_token",
		re:   regexp.MustCompile(`(?:sk-ant-[A-Za-z0-9_-]{10,}|sk-proj-[A-Za-z0-9_-]{10,}|sk-[A-Za-z0-9]{20,}|xai-[A-Za-z0-9_-]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|bf_[A-Za-z0-9_-]{16,}|Bearer [A-Za-z0-9._-]{20,})`),
		allow: func(m string) bool {
			up := strings.ToUpper(m)
			return strings.Contains(up, "REDACTED") || strings.Contains(up, "EXAMPLE") || strings.Contains(up, "PLACEHOLDER")
		},
	},
	{
		name: "private_key_header",
		re:   regexp.MustCompile(`-----BEGIN ([A-Z ]+ )?PRIVATE KEY-----`),
	},
	{
		name: "macos_var_folders",
		re:   regexp.MustCompile(`(?:/private)?/var/folders/[A-Za-z0-9_-]{2}/[A-Za-z0-9_+-]{8,}`),
		allow: func(m string) bool {
			up := strings.ToUpper(m)
			return strings.Contains(up, "REDACTED") || strings.Contains(up, "EXAMPLE") || strings.Contains(up, "PLACEHOLDER")
		},
	},
	{
		name: "os_version_user_agent",
		re:   regexp.MustCompile(`(?i)(?:Mac\s*OS(?:\s+X)?\s+\d+\.\d+(?:\.\d+)?(?:\s*;\s*[A-Za-z0-9_.-]+)?|Windows\s+NT\s+\d+\.\d+(?:\.\d+)?|Darwin/\d+\.\d+(?:\.\d+)?|herdr/\d+\.\d+(?:\.\d+)?)`),
		allow: func(m string) bool {
			up := strings.ToUpper(m)
			return strings.Contains(up, "REDACTED") || strings.Contains(up, "EXAMPLE") || strings.Contains(up, "PLACEHOLDER")
		},
	},
	{
		name: "tailscale_or_cgnat_ip",
		re:   regexp.MustCompile(`(?:^|[^0-9.])(100\.(?:6[4-9]|[7-9][0-9]|1[0-1][0-9]|12[0-7])\.\d{1,3}\.\d{1,3})(?:[^0-9.]|$)`),
	},
	{
		name: "private_ipv4",
		re:   regexp.MustCompile(`(?:^|[^0-9.])((?:192\.168\.\d{1,3}\.\d{1,3})|(?:10\.\d{1,3}\.\d{1,3}\.\d{1,3})|(?:172\.(?:1[6-9]|2[0-9]|3[0-1])\.\d{1,3}\.\d{1,3}))(?:[^0-9.]|$)`),
	},
}

func isPlaceholderUser(user string) bool {
	switch strings.ToLower(user) {
	case "me", "user", "example", "placeholder", "test", "alice", "bob", "dev":
		return true
	}
	return false
}

func extraDenyTerms() []string {
	raw := os.Getenv("BONFIRE_SANITIZE_DENY")
	if raw == "" {
		return nil
	}
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if t := strings.TrimSpace(part); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func isBinaryData(data []byte) bool {
	sample := data
	if len(sample) > 8192 {
		sample = sample[:8192]
	}
	return bytes.IndexByte(sample, 0) >= 0
}

// decodePercentLenient decodes %XX hex escape sequences in s without failing on
// stray or malformed '%' characters.
func decodePercentLenient(s string) string {
	if !strings.ContainsRune(s, '%') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			hi, ok1 := unhex(s[i+1])
			lo, ok2 := unhex(s[i+2])
			if ok1 && ok2 {
				b.WriteByte(hi<<4 | lo)
				i += 2
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func unhex(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	default:
		return 0, false
	}
}

// unescapeJSONPathSlashes normalizes JSON-escaped slash and backslash sequences
// (e.g. `\/Users\/`, `\u002fUsers\u002f`, `\\Users\\`) so path leak rules catch
// serialized JSON strings as well as raw paths.
func unescapeJSONPathSlashes(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	r := strings.NewReplacer(
		`\/`, `/`,
		`\u002f`, `/`,
		`\u002F`, `/`,
		`\u005c`, `\`,
		`\u005C`, `\`,
		`\\`, `\`,
	)
	out := r.Replace(s)
	// Handle double-escaped JSON strings (JSON inside JSONL "line" string).
	if strings.Contains(out, `\/`) || strings.Contains(out, `\u002f`) || strings.Contains(out, `\u002F`) {
		out = r.Replace(out)
	}
	return out
}

func normalizedScanVariants(line string) []string {
	variants := []string{line}
	add := func(v string) {
		if v == "" {
			return
		}
		for _, prev := range variants {
			if prev == v {
				return
			}
		}
		variants = append(variants, v)
	}
	unesc := unescapeJSONPathSlashes(line)
	add(unesc)
	pct := decodePercentLenient(line)
	add(pct)
	add(unescapeJSONPathSlashes(pct))
	add(decodePercentLenient(unesc))
	// Handle double percent-encoding (e.g. %252FUsers%252F).
	if strings.ContainsRune(pct, '%') {
		pct2 := decodePercentLenient(pct)
		add(pct2)
		add(unescapeJSONPathSlashes(pct2))
	}
	return variants
}

// ScanBytes checks fixture content for leaked usernames, personal paths (raw,
// URL-encoded, and JSON-escaped), macOS per-user /var/folders temp directories,
// OS-version user agents, encoded Claude project directory paths, emails, tokens,
// private keys, private/Tailscale IP addresses, and any extra comma-separated
// terms in BONFIRE_SANITIZE_DENY.
func ScanBytes(name string, data []byte) []Finding {
	if isBinaryData(data) {
		return nil
	}
	denyTerms := extraDenyTerms()
	var findings []Finding
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := sc.Text()
		variants := normalizedScanVariants(line)
		seen := map[string]bool{}
		for _, variant := range variants {
			for _, r := range sanitizeRules {
				matches := r.re.FindAllString(variant, -1)
				for _, m := range matches {
					trimmed := strings.TrimSpace(m)
					if r.allow != nil && r.allow(trimmed) {
						continue
					}
					snip := truncateSnippet(trimmed, 80)
					key := r.name + "\x00" + snip
					if seen[key] {
						continue
					}
					seen[key] = true
					findings = append(findings, Finding{
						File:    name,
						Line:    lineNo,
						Rule:    r.name,
						Snippet: snip,
					})
				}
			}
			if len(denyTerms) > 0 {
				lower := strings.ToLower(variant)
				for _, term := range denyTerms {
					if strings.Contains(lower, strings.ToLower(term)) {
						snip := truncateSnippet(term, 80)
						key := "env_deny_term\x00" + snip
						if seen[key] {
							continue
						}
						seen[key] = true
						findings = append(findings, Finding{
							File:    name,
							Line:    lineNo,
							Rule:    "env_deny_term",
							Snippet: snip,
						})
					}
				}
			}
		}
	}
	return findings
}

func truncateSnippet(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

// CheckFixturesSanitized walks dir (scanning all non-binary files regardless of
// extension) and fails t if any file contains unsanitized personal info or secrets.
func CheckFixturesSanitized(t testing.TB, dir string) {
	t.Helper()
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("fixtures dir %q: %v", dir, err)
	}
	if !info.IsDir() {
		t.Fatalf("fixtures path %q is not a directory", dir)
	}
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if isBinaryData(data) {
			return nil
		}
		rel, _ := filepath.Rel(dir, path)
		for _, f := range ScanBytes(rel, data) {
			t.Errorf("unsanitized fixture %s:%d [%s]: %q", f.File, f.Line, f.Rule, f.Snippet)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk fixtures %q: %v", dir, err)
	}
}
