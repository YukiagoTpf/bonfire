//go:build linux

package runtimeenv

import "testing"

func TestParseStatParent(t *testing.T) {
	for stat, want := range map[string]int{
		"1234 (claude) S 77 1234 1234 0 -1 4194560": 77,
		"1234 (we ird) (name) R 88 1 1":             88,
		"garbage":                                   0,
		"1234 (x)":                                  0,
	} {
		if got := parseStatParent(stat); got != want {
			t.Errorf("parseStatParent(%q) = %d, want %d", stat, got, want)
		}
	}
}
