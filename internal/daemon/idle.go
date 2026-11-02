package daemon

import (
	"bufio"
	"context"
	"strconv"
	"strings"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// How long the computer has gone without keyboard or mouse input, for the
// hub to tell whether someone is at it (docs/architecture.md §9.1). It is
// the machine's: the daemon on Windows answers for its WSL environments.

// idleTimeout bounds asking the system.
const idleTimeout = 2 * time.Second

// inputIdleReply answers the hub's InputIdleRequest.
func inputIdleReply(ctx context.Context) *pb.Envelope {
	ctx, cancel := context.WithTimeout(ctx, idleTimeout)
	defer cancel()
	out := &pb.InputIdle{}
	if d, ok := inputIdle(ctx); ok {
		out.Known, out.IdleMs = true, uint64(d.Milliseconds())
	}
	return &pb.Envelope{Body: &pb.Envelope_InputIdle{InputIdle: out}}
}

// parseHIDIdle reads HIDIdleTime, in nanoseconds, from what
// `ioreg -c IOHIDSystem` prints (macOS).
func parseHIDIdle(out string) (time.Duration, bool) {
	sc := bufio.NewScanner(strings.NewReader(out))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if !ok || strings.TrimSpace(k) != `"HIDIdleTime"` {
			continue
		}
		ns, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err != nil || ns < 0 {
			return 0, false
		}
		return time.Duration(ns), true
	}
	return 0, false
}
