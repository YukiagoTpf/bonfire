package proc

import (
	"testing"
	"time"
)

func TestParseEtime(t *testing.T) {
	for s, want := range map[string]time.Duration{
		"00:07":      7 * time.Second,
		"12:03":      12*time.Minute + 3*time.Second,
		"01:02:03":   time.Hour + 2*time.Minute + 3*time.Second,
		"2-01:00:00": 49 * time.Hour,
	} {
		if got, ok := ParseEtime(s); !ok || got != want {
			t.Errorf("%q: %v %v", s, got, ok)
		}
	}
	if _, ok := ParseEtime("soon"); ok {
		t.Error("garbage parsed")
	}
}
