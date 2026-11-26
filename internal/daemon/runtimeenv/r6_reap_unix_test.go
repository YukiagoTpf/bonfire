//go:build !windows

package runtimeenv

import (
	"context"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// R6 low 3: once the child is reaped its pid may be handed out again, so
// the stream stops signaling its group at once, not only after the pipes
// drain (up to execCloseWaitDelay while a background child holds them).
func TestR6ExecStreamStopsSignalingOnceReaped(t *testing.T) {
	s, err := startOSExecStream(context.Background(), runtime.LaunchSpec{
		// The background sleep keeps stdout open for a second after sh exits.
		Argv: []string{"/bin/sh", "-c", "sleep 1 & exit 0"},
	}, map[string]string{"PATH": "/usr/bin:/bin"})
	if err != nil {
		t.Skip(err)
	}
	defer func() { _ = s.Close() }()
	select {
	case <-s.cmdDone:
	case <-time.After(5 * time.Second):
		t.Fatal("sh did not exit")
	}
	select {
	case <-s.waitDone:
		t.Skip("pipes drained before the check; nothing to tell apart")
	default:
	}
	p := s.procCtrl.(*unixExecProcess)
	p.mu.Lock()
	closed := p.closed
	p.mu.Unlock()
	if !closed {
		t.Fatal("the group of a reaped child can still be signaled")
	}
}
