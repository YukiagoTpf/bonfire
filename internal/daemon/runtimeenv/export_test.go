package runtimeenv

import (
	"context"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// UserTextsForTest lists fixed texts this package sends to the App, for
// the user-text audit in r5_test.go: some are only reached on races or in
// background work a black-box test cannot trigger on demand.
func UserTextsForTest() map[string]string {
	texts := map[string]string{
		"env_shutting_down":    msgEnvShuttingDown,
		"env_starting":         msgEnvStarting,
		"env_start_failed":     msgEnvStartFailed,
		"session_not_found":    msgSessionNotFound,
		"session_ending":       msgSessionEnding,
		"end_session_no_perm":  msgEndSessionNoPerm,
		"end_session_failed":   msgEndSessionFailed,
		"session_faulted":      msgSessionFaulted,
		"session_unavailable":  msgSessionUnavailable,
		"session_reach_later":  msgSessionReachLater,
		"holder_binary_absent": ErrHolderBinaryMissing.Error(),
	}
	for _, kind := range []runtime.BackgroundKind{runtime.BgShell, runtime.BgAgent, runtime.BgWorkflow, runtime.BgMonitor, runtime.BgSchedule, "unknown"} {
		texts["lost_task_"+string(kind)] = lostTaskLabel(runtime.BackgroundTask{Kind: kind})
		texts["lost_task_described_"+string(kind)] = lostTaskLabel(runtime.BackgroundTask{Kind: kind, Description: "整理日志"})
	}
	return texts
}

// ReattachClosedSessionForTest is what a send's retry gets when the session
// it retries was closed meanwhile.
func ReattachClosedSessionForTest() error {
	e, err := New(Config{})
	if err != nil {
		return err
	}
	return e.reattachSessionLocked(context.Background(), &rtSession{closed: true}, false)
}

// FailTurnLogWritesForTest makes every rewrite of a turns.jsonl fail until
// it is called with false.
func FailTurnLogWritesForTest(fail bool) { testFailTurnLogWrites.Store(fail) }
