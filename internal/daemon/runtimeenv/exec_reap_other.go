//go:build !linux && !windows

package runtimeenv

// BeforeReap does nothing here: without waitid(WNOWAIT) the child cannot be
// waited for unreaped, and once it is reaped its pid, and so its group id,
// may be another process's. Children it left behind in its group live on
// until Close or their own end.
func (p *unixExecProcess) BeforeReap() {}
