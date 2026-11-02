package hub

import (
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Someone at the computer (docs/architecture.md §8.1, §9.1,
// ui-research.md R16): a finished turn is not pushed to phones while the
// computer its session runs on has had keyboard or mouse input lately.
// The machine says how long it has been idle when asked; one that cannot
// tell, or does not answer in time, counts as nobody there.

// Variables for tests.
var (
	// Input this recent means someone is at the computer. With the minute
	// a finished turn waits, that is input from a minute before its end.
	atComputerIdle = 2 * time.Minute
	idleAskTimeout = 3 * time.Second
)

// The Enter that started the turn is not someone staying at the computer.
const turnStartInput = 15 * time.Second

// computerInUseOnce returns a check, asked of the machine at most once,
// whether someone uses the computer a finished turn ran on.
func (h *Hub) computerInUseOnce(s *pb.SessionSummary) func() bool {
	var asked, inUse bool
	return func() bool {
		if !asked {
			asked, inUse = true, h.computerInUse(s)
		}
		return inUse
	}
}

// computerInUse reports whether the computer of a session had input after
// its last turn started, and within atComputerIdle.
func (h *Hub) computerInUse(s *pb.SessionSummary) bool {
	ref := s.GetRef()
	reply, err := h.forward(ref.GetMachineId(), ref.GetEnvId(),
		&pb.Envelope{Body: &pb.Envelope_InputIdleRequest{InputIdleRequest: &pb.InputIdleRequest{}}}, idleAskTimeout)
	idle := reply.GetInputIdle()
	if err != nil || !idle.GetKnown() {
		if err != nil {
			h.log.Debug("asking the computer's idle time failed", "machine", ref.GetMachineId(), "err", err)
		}
		return false
	}
	return usedDuringTurn(h.now(), time.Duration(idle.GetIdleMs())*time.Millisecond, s)
}

// usedDuringTurn tells input idle long ago as someone at the computer
// for a finished turn: recent enough, and not just the turn's start.
func usedDuringTurn(now time.Time, idle time.Duration, s *pb.SessionSummary) bool {
	if idle >= atComputerIdle {
		return false
	}
	if s.GetLastTurnDurationMs() > 0 && s.GetLastTurnEndedAtMs() > 0 {
		start := time.UnixMilli(s.GetLastTurnEndedAtMs() - s.GetLastTurnDurationMs())
		if !now.Add(-idle).After(start.Add(turnStartInput)) {
			return false
		}
	}
	return true
}
