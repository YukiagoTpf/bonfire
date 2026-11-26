package runtimeenv

import "time"

// deniedIdentity classifies a pid the daemon may not open (Windows
// ERROR_ACCESS_DENIED) from the creation time a system-wide process list
// gives without opening it (R6 low 5): gone from the list is dead, another
// creation time is a recycled pid, and only the recorded one (or none to
// compare) is a process this user may not touch.
func deniedIdentity(recorded time.Time, listed time.Time, found bool) procIdentityState {
	switch {
	case !found:
		return procDead
	case recorded.IsZero() || listed.IsZero():
		return procPermDenied
	case !listed.Equal(recorded):
		return procRecycled
	default:
		return procPermDenied
	}
}
