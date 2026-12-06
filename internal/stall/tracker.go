// Package stall detects turns with no observed progress (docs/protocol.md §5.10).
package stall

import "time"

// Tracker follows one session. Its owner supplies observation times and
// serializes calls. The zero value is disabled.
type Tracker struct {
	minutes int
	last    time.Time
	backoff uint32 // number of stall episodes that resumed this turn, capped at two
	step    uint32
	cleared bool // a reported step was cleared since the last Check
}

// New uses the configured first wait in minutes. An omitted value uses 12.
func New(minutes *int) Tracker {
	if minutes == nil {
		return Tracker{minutes: 12}
	}
	return Tracker{minutes: *minutes}
}

func (t *Tracker) TurnStarted(at time.Time) {
	t.TurnEnded()
	if t.minutes > 0 {
		t.last = at
	}
}

func (t *Tracker) TurnEnded() {
	t.cleared = t.cleared || t.step != 0
	t.step, t.backoff = 0, 0
	t.last = time.Time{}
}

func (t *Tracker) Progress(at time.Time) {
	if t.last.IsZero() {
		return
	}
	if t.step != 0 {
		t.backoff = min(t.backoff+1, 2)
		t.cleared = true
		t.step = 0
	}
	t.last = at
}

// LastProgress is zero outside a monitored turn.
func (t *Tracker) LastProgress() time.Time { return t.last }

// State returns the pair to include in a session report.
func (t *Tracker) State() (int64, uint32) {
	if t.step == 0 {
		return 0, 0
	}
	return t.last.UnixMilli(), t.step
}

// Check advances the step and tells whether the pair changed since the last check.
func (t *Tracker) Check(now time.Time) (sinceMs int64, step uint32, changed bool) {
	prev := t.step
	if !t.last.IsZero() {
		silence := now.Sub(t.last)
		for i, unit := range [...]time.Duration{time.Minute, 150 * time.Second, 5 * time.Minute} {
			// Divide the elapsed time so even a very large minute setting is safe.
			if level := uint32(i + 1); level > t.backoff && silence/unit >= time.Duration(t.minutes) {
				t.step = max(t.step, level)
			}
		}
	}
	changed = t.cleared || t.step != prev
	t.cleared = false
	sinceMs, step = t.State()
	return
}
