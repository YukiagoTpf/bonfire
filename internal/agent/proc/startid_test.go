package proc

import "testing"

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
