//go:build !windows

package daemon

// beforeRestart has nothing to arrange: launchd keeps the daemon alive and
// systemd restarts it when it exits with ExitUpdated.
func beforeRestart() error { return nil }
