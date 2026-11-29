package runtimeenv

import pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"

// LocalAttention is used by the local daemon socket even when Firelink is offline.
func (e *Env) LocalAttention() (working, waiting int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, session := range e.sessions {
		if session.closed || session.sleeping {
			continue
		}
		switch reportedStatusLocked(session) {
		case pb.HostStatus_HOST_STATUS_WORKING:
			working++
		case pb.HostStatus_HOST_STATUS_BLOCKED:
			waiting++
		}
	}
	return working, waiting
}
