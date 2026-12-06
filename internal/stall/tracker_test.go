package stall

import (
	"testing"
	"time"
)

func check(t *testing.T, tracker *Tracker, now time.Time, since int64, step uint32, changed bool) {
	t.Helper()
	gotSince, gotStep, gotChanged := tracker.Check(now)
	if gotSince != since || gotStep != step || gotChanged != changed {
		t.Fatalf("at %v: got (%d, %d, %t), want (%d, %d, %t)", now, gotSince, gotStep, gotChanged, since, step, changed)
	}
}

func TestStepsAndRecovery(t *testing.T) {
	start := time.Unix(1000, 0)
	tracker := New(nil)
	check(t, &tracker, start, 0, 0, false)
	tracker.TurnStarted(start)
	var since int64
	for i, wait := range []time.Duration{12 * time.Minute, 30 * time.Minute, time.Hour} {
		now := start.Add(wait)
		check(t, &tracker, now.Add(-time.Millisecond), since, uint32(i), false)
		since = start.UnixMilli()
		check(t, &tracker, now, start.UnixMilli(), uint32(i+1), true)
		check(t, &tracker, now, start.UnixMilli(), uint32(i+1), false)
	}
	tracker.TurnEnded()
	tracker.Progress(start.Add(2 * time.Hour))
	check(t, &tracker, start.Add(3*time.Hour), 0, 0, true)
	check(t, &tracker, start.Add(4*time.Hour), 0, 0, false)
}

func TestBackoffWithinTurn(t *testing.T) {
	now := time.Unix(1000, 0)
	tracker := New(nil)
	tracker.TurnStarted(now)
	for _, episode := range []struct {
		wait time.Duration
		step uint32
	}{{12 * time.Minute, 1}, {30 * time.Minute, 2}, {time.Hour, 3}, {time.Hour, 3}} {
		due := now.Add(episode.wait)
		check(t, &tracker, due.Add(-time.Millisecond), 0, 0, false)
		check(t, &tracker, due, now.UnixMilli(), episode.step, true)
		tracker.Progress(due)
		now = due.Add(time.Second)
		tracker.Progress(now)
		check(t, &tracker, now, 0, 0, true)
	}
	tracker.TurnEnded()
	tracker.TurnStarted(now)
	check(t, &tracker, now.Add(12*time.Minute), now.UnixMilli(), 1, true)
}

func TestConfiguredMinutes(t *testing.T) {
	now := time.Unix(1000, 0)
	one := New(new(1))
	one.TurnStarted(now)
	check(t, &one, now.Add(time.Minute), now.UnixMilli(), 1, true)
	check(t, &one, now.Add(150*time.Second), now.UnixMilli(), 2, true)
	check(t, &one, now.Add(5*time.Minute), now.UnixMilli(), 3, true)
	off := New(new(0))
	off.TurnStarted(now)
	off.Progress(now)
	check(t, &off, now.Add(24*time.Hour), 0, 0, false)
}
