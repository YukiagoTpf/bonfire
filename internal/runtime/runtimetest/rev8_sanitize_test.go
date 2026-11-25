package runtimetest

import (
	"strings"
	"testing"
)

// R8: a path percent-encoded more times than maxNormalizeRounds is never fully
// decoded, yet the line is reported neither as a leak nor as undecidable.
func TestR8ScanBytesDeepEncodingMissesLeak(t *testing.T) {
	enc := "/Users/realperson/proj"
	for range 40 {
		enc = strings.ReplaceAll(enc, "%", "%25")
		enc = strings.ReplaceAll(enc, "/", "%2F")
	}
	f := ScanBytes("deep.jsonl", []byte(`{"line":"`+enc+`"}`+"\n"))
	if len(f) == 0 {
		t.Fatalf("40x percent-encoded personal path: no finding (neither leak nor undecidable)")
	}
}

// R8: a line longer than the scanner's 16 MiB limit stops the scan silently; the
// lines after it are never checked.
func TestR8ScanBytesLongLineHidesLaterLeak(t *testing.T) {
	long := `{"img":"` + strings.Repeat("A", 17<<20) + `"}`
	f := ScanBytes("long.jsonl", []byte(long+"\n"+`{"cwd":"/Users/realperson/proj"}`+"\n"))
	if len(f) == 0 {
		t.Fatalf("leak after a >16 MiB line not reported")
	}
}
