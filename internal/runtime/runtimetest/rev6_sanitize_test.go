package runtimetest

import (
	"os"
	"path/filepath"
	"testing"
)

func TestZZRev6SanitizeForms(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want bool
	}{
		{"pct lower", `{"uri":"file:%2f%2f%2fUsers%2fjohn%2fproj"}`, true},
		{"file uri", `{"uri":"file:///Users/john/proj"}`, true},
		{"json u002f in jsonl line", `{"line":"{\"p\":\"\\u002fUsers\\u002fjohn\\u002fx\"}"}`, true},
		{"escaped slash triple nested", `{"line":"{\"out\":\"{\\\"p\\\":\\\"\\\\/Users\\\\/john\\\"}\"}"}`, true},
		{"json escaped slash", `{"p":"\/home\/john\/x"}`, true},
		{"var folders pct", `{"p":"%2Fvar%2Ffolders%2Fab%2Fcdefghij123%2FT"}`, true},
		{"windows fwd slash lower", `{"uri":"file:///c:/users/john/proj"}`, true},
		{"windows fwd slash upper", `{"uri":"file:///C:/Users/john/proj"}`, true},
		{"windows pct lower", `{"uri":"file:///c%3A/users/john/proj"}`, true},
		{"windows backslash lower", `{"p":"c:\\users\\john\\x"}`, true},
		{"double pct", `{"p":"%252Fhome%252Fjohn"}`, true},
		{"plus-encoded space path", `{"p":"/Users/john+doe"}`, true},
		{"placeholder ok", `{"p":"%2Fhome%2Fme%2Fproj"}`, false},
		{"percent text ok", `{"t":"progress 100%2F200 done, 50%"}`, false},
		{"printf verbs ok", `{"t":"%d items %s"}`, false},
		{"hex-like ok", `{"t":"color %2Fabc"}`, false},
	}
	for _, tc := range cases {
		got := len(ScanBytes("x.jsonl", []byte(tc.in+"\n"))) > 0
		if got != tc.want {
			t.Errorf("%s: flagged=%v want %v (%s)", tc.name, got, tc.want, tc.in)
		}
	}
}

func TestZZRev6ScanAllAdapterTestdata(t *testing.T) {
	root := "../"
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() && d.Name() == "testdata" {
			t.Logf("scan %s", p)
			CheckFixturesSanitized(t, p)
			return filepath.SkipDir
		}
		return nil
	})
}
