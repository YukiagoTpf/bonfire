package runtimeenv

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// The saved steers stay bounded: the oldest go first.
func TestSentSteersBounded(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	m := map[string]sentSteer{}
	for i := range maxSentSteers + 44 {
		m["s"+strconv.Itoa(i)] = sentSteer{At: base.Add(time.Duration(i) * time.Second), Text: "x"}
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

// Their text is bounded too; a single long one stays.
func TestSentSteersTextBounded(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	big := strings.Repeat("y", maxSentSteerBytes/3+1)
	m := map[string]sentSteer{}
	for i := range 4 {
		m["s"+strconv.Itoa(i)] = sentSteer{At: base.Add(time.Duration(i) * time.Second), Text: big}
	}
	capSentSteersLocked(m)
	if len(m) != 2 {
		t.Fatalf("%d kept, want the 2 newest", len(m))
	}
	if _, ok := m["s3"]; !ok {
		t.Fatal("the newest dropped")
	}
	one := map[string]sentSteer{"a": {At: base, Text: strings.Repeat("z", maxSentSteerBytes+5)}}
	capSentSteersLocked(one)
	if len(one) != 1 {
		t.Fatal("a single long steer dropped")
	}
}

// Attachments weigh too: steers of attachments alone stay bounded.
func TestSentSteersAttachmentsBounded(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	long := strings.Repeat("p", maxSentSteerBytes/3+1)
	m := map[string]sentSteer{}
	for i := range 4 {
		m["s"+strconv.Itoa(i)] = sentSteer{At: base.Add(time.Duration(i) * time.Second),
			Attachments: []runtime.Attachment{{Name: "a.png", Path: long}}}
	}
	capSentSteersLocked(m)
	if len(m) != 2 {
		t.Fatalf("%d kept, want the 2 newest", len(m))
	}
}
