package runtimetest

import "testing"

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
