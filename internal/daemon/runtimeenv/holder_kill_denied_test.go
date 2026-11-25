package runtimeenv

import (
	"testing"
	"time"
)

func TestDeniedIdentity(t *testing.T) {
	rec := time.Unix(1_760_000_000, 123)
	for _, c := range []struct {
		name          string
		recorded, got time.Time
		found         bool
		want          procIdentityState
	}{
		{"gone", rec, time.Time{}, false, procDead},
		{"same process", rec, rec, true, procPermDenied},
		{"pid reused", rec, rec.Add(-time.Hour), true, procRecycled},
		{"no record", time.Time{}, rec, true, procPermDenied},
		{"list without time", rec, time.Time{}, true, procPermDenied},
	} {
		if got := deniedIdentity(c.recorded, c.got, c.found); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
