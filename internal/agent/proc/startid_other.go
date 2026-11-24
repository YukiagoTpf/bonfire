//go:build !linux

package proc

// StartID is "" outside Linux: macOS's ps derives the elapsed time from the
// same wall clock StartTime subtracts it from, and Windows reports the
// creation time itself, so StartTime does not move when the clock is set.
func StartID(pid int) string { return "" }
