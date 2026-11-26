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

func TestSameStartID(t *testing.T) {
	const boot, other = "0f1e2d3c-aaaa-bbbb-cccc-000000000001", "0f1e2d3c-aaaa-bbbb-cccc-000000000002"
	for _, c := range []struct {
		recorded, current string
		want              bool
	}{
		{formatStartID(boot, 100), formatStartID(boot, 100), true},
		{formatStartID(boot, 100), formatStartID(boot, 101), false},
		// Same ticks in another boot: another process.
		{formatStartID(boot, 100), formatStartID(other, 100), false},
		// A record from before boot ids were kept compares by ticks.
		{"linux-stat:100", formatStartID(boot, 100), true},
		{"linux-stat:100", formatStartID(boot, 101), false},
		{formatStartID(boot, 100), "linux-stat:100", true},
		{"windows:1", "windows:1", true},
		{"windows:1", "linux-stat:1", false},
	} {
		if got := SameStartID(c.recorded, c.current); got != c.want {
			t.Errorf("SameStartID(%q, %q) = %v", c.recorded, c.current, got)
		}
	}
	if b, ticks, ok := parseStartID(formatStartID(boot, 42)); !ok || b != boot || ticks != 42 {
		t.Errorf("round trip: %q %d %v", b, ticks, ok)
	}
}
