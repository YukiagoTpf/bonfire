package runtimeenv

import (
	"strconv"
	"testing"
	"time"
)

// The saved steer ids stay bounded: the oldest go first.
func TestSentSteersBounded(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	m := map[string]time.Time{}
	for i := range maxSentSteers + 44 {
		m["s"+strconv.Itoa(i)] = base.Add(time.Duration(i) * time.Second)
	}
	capSentSteersLocked(m)
	if len(m) != maxSentSteers {
		t.Fatalf("%d ids kept, want %d", len(m), maxSentSteers)
	}
	for i := range 44 {
		if _, ok := m["s"+strconv.Itoa(i)]; ok {
			t.Fatalf("old id s%d kept", i)
		}
	}
	if _, ok := m["s"+strconv.Itoa(maxSentSteers+43)]; !ok {
		t.Fatal("the newest id dropped")
	}
}
