package proc

import (
	"testing"
	"time"
)

func TestParseStatStartTime(t *testing.T) {
	// Field 22 is 987654; the name holds a space and a ')'.
	const rest = " S 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 987654 20 21"
	for stat, want := range map[string]uint64{
		"4242 (bonfire-holder)" + rest:        987654,
		"4242 (odd ) name (x))" + rest:        987654,
		"4242 (bonfire-holder)" + rest + "\n": 987654,
	} {
		if got, ok := parseStatStartTime(stat); !ok || got != want {
			t.Errorf("%q: %d %v", stat, got, ok)
		}
	}
	for _, stat := range []string{"", "4242 bonfire-holder S 1", "4242 (short) S 1 2 3", "4242 (x) S 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 soon"} {
		if _, ok := parseStatStartTime(stat); ok {
			t.Errorf("%q parsed", stat)
		}
	}
}

func TestStartTimeFromStat(t *testing.T) {
	const stat = "4242 (bonfire-holder) S 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 12345 20 21"
	const sys = "cpu  1 2 3\nintr 5\nbtime 1700000000\nprocesses 9\n"
	got, ok := startTimeFromStat(stat, sys, 100)
	// 12345 ticks at 100 Hz are 123.45 s after boot.
	if want := time.Unix(1700000123, 450_000_000); !ok || !got.Equal(want) {
		t.Fatalf("start = %v %v, want %v", got, ok, want)
	}
	for _, c := range []struct{ stat, sys string }{
		{stat, "cpu 1\n"},
		{stat, "btime soon\n"},
		{"4242 (x) S 1", sys},
	} {
		if _, ok := startTimeFromStat(c.stat, c.sys, 100); ok {
			t.Errorf("%q / %q parsed", c.stat, c.sys)
		}
	}
	if _, ok := startTimeFromStat(stat, sys, 0); ok {
		t.Error("zero hz parsed")
	}
}
