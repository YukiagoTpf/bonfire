package runtimetest

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestScanBytesEncodedAndEscapedPaths(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		wantRule string
	}{
		{
			name:     "url_encoded_macos_user",
			input:    `{"path":"file://%2FUsers%2Frealperson%2Fcode"}`,
			wantRule: "macos_user_path",
		},
		{
			name:     "url_encoded_var_folders",
			input:    `{"path":"/home/me/.grok/sessions/%2Fvar%2Ffolders%2F4r%2Fdm8tmg615zj18t6ybg36hvfw0000gn%2FT%2Ftmp1/plan.md"}`,
			wantRule: "macos_var_folders",
		},
		{
			name:     "double_url_encoded_var_folders",
			input:    `{"path":"%252Fvar%252Ffolders%252F4r%252Fdm8tmg615zj18t6ybg36hvfw0000gn%252FT%252Fx"}`,
			wantRule: "macos_var_folders",
		},
		{
			name:     "json_escaped_slashes_macos_user",
			input:    `{"path":"\/Users\/realperson\/proj"}`,
			wantRule: "macos_user_path",
		},
		{
			name:     "json_unicode_escaped_slashes_var_folders",
			input:    `{"path":"\u002fvar\u002ffolders\u002f4r\u002fdm8tmg615zj18t6ybg36hvfw0000gn\u002fT"}`,
			wantRule: "macos_var_folders",
		},
		{
			name:     "url_encoded_windows_user",
			input:    `{"path":"C%3A%5CUsers%5Crealperson%5Cproj"}`,
			wantRule: "windows_user_path",
		},
		{
			name:     "placeholder_url_encoded_allowed",
			input:    `{"path":"/home/me/.grok/sessions/%2Fhome%2Fme%2Fproj/plan.md"}`,
			wantRule: "",
		},
		{
			name:     "placeholder_json_escaped_allowed",
			input:    `{"path":"\/home\/me\/proj"}`,
			wantRule: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			findings := ScanBytes("test.jsonl", []byte(tc.input+"\n"))
			if tc.wantRule == "" {
				if len(findings) != 0 {
					t.Fatalf("expected no findings, got %+v", findings)
				}
				return
			}
			for _, f := range findings {
				if f.Rule == tc.wantRule {
					return
				}
			}
			t.Fatalf("expected finding with rule %q, got %+v", tc.wantRule, findings)
		})
	}
}

// Escaping and encoding are undone until nothing changes, not a fixed number of
// rounds: a path wrapped in JSON six levels deep, then percent-encoded twice, is
// still caught.
func TestScanBytesDecodesToFixpoint(t *testing.T) {
	line := `/Users/realperson/proj`
	for range 6 {
		b, err := json.Marshal(map[string]string{"line": line})
		if err != nil {
			t.Fatal(err)
		}
		line = strings.ReplaceAll(string(b), `/`, `\/`)
	}
	line = url.QueryEscape(url.QueryEscape(line))
	if f := ScanBytes("deep.jsonl", []byte(line+"\n")); len(f) == 0 {
		t.Fatalf("deeply nested path not flagged: %.120s...", line)
	}
	if f := ScanBytes("ok.jsonl", []byte(strings.ReplaceAll(line, "realperson", "me")+"\n")); len(f) != 0 {
		t.Fatalf("placeholder path flagged: %+v", f)
	}
}

// Round-7 low 14: an adversarial line with many decodable forms is reported as
// undecidable (and fast) instead of being scanned form by form.
func TestScanBytesCapsDecodedForms(t *testing.T) {
	// 12 levels of JSON slash escaping times 12 levels of %25 nesting: ~169 forms.
	jsonEsc := "/"
	for range 12 {
		jsonEsc = strings.ReplaceAll(jsonEsc, `\`, `\\`)
		jsonEsc = strings.ReplaceAll(jsonEsc, "/", `\/`)
	}
	pct := "%2F"
	for range 12 {
		pct = strings.ReplaceAll(pct, "%", "%25")
	}
	line := strings.Repeat(jsonEsc+"x"+pct+"y", 4)
	// Fast because the forms are capped, not because the machine is: check the cap.
	if variants, complete := normalizedScanVariants(line); complete || len(variants) > maxScanVariants {
		t.Errorf("normalizedScanVariants: %d forms, complete=%v; want at most %d and incomplete", len(variants), complete, maxScanVariants)
	}
	start := time.Now()
	findings := ScanBytes("adversarial.jsonl", []byte(line+"\n"))
	// Only a backstop against scanning form by form (minutes); about 1 s under -race
	// on a laptop, a few on a loaded CI runner.
	if d := time.Since(start); d > 60*time.Second {
		t.Errorf("scan took %v", d)
	}
	var undecidable bool
	for _, f := range findings {
		undecidable = undecidable || f.Rule == "undecidable"
	}
	if !undecidable {
		t.Fatalf("findings = %+v, want an undecidable finding", findings)
	}
	if f := ScanBytes("ok.jsonl", []byte(`{"t":1,"dir":"in","line":"{\"path\":\"\\/home\\/me\\/proj\"}"}`+"\n")); len(f) != 0 {
		t.Fatalf("ordinary nested line flagged: %+v", f)
	}
}
