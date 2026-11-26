package runtimeenv

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// UserTextsForTest lists fixed texts this package sends to the App, for
// the user-text audit in r5_test.go: some are only reached on races or in
// background work a black-box test cannot trigger on demand.
func UserTextsForTest() map[string]string {
	texts := map[string]string{
		"env_shutting_down":          msgEnvShuttingDown,
		"env_starting":               msgEnvStarting,
		"env_start_failed":           msgEnvStartFailed,
		"session_not_found":          msgSessionNotFound,
		"session_ending":             msgSessionEnding,
		"end_session_no_perm":        msgEndSessionNoPerm,
		"end_session_failed":         msgEndSessionFailed,
		"session_faulted":            msgSessionFaulted,
		"session_unavailable":        msgSessionUnavailable,
		"session_reach_later":        msgSessionReachLater,
		"holder_binary_absent":       ErrHolderBinaryMissing.Error(),
		"turn_not_found_rewind":      fmt.Sprintf(msgTurnNotFound, "回退"),
		"turn_not_found_fork":        fmt.Sprintf(msgTurnNotFound, "分叉"),
		"turn_no_anchor_rewind":      fmt.Sprintf(msgTurnNoAnchor, "回退"),
		"turn_no_anchor_fork":        fmt.Sprintf(msgTurnNoAnchor, "分叉"),
		"cancel_unsupported":         msgCancelUnsupported,
		"cancel_not_allowed":         msgCancelNotAllowed,
		"cancel_use_buttons":         msgCancelUseButtons,
		"history_reload_failed":      msgHistoryReloadFailed,
		"history_reload_partial":     msgHistoryReloadPartial,
		"history_import_partial":     msgHistoryImportPartial,
		"history_reload_interrupted": msgHistoryReloadInterrupted,
		"history_reload_timed_out":   msgHistoryReloadTimedOut,
		"cancel_with_answer":         msgCancelWithAnswer,
		"queue_save_failed":          msgQueueSaveFailed,
		"queue_not_found":            msgQueueNotFound,
		"queue_which":                msgQueueWhich,
		"queue_unknown_action":       msgQueueUnknownAction,
		"queue_send_now_steer":       msgQueueSendNowNoSteer,
		"queue_steer_files":          msgQueueSteerFiles,
		"queue_still_busy":           msgQueueStillBusy,
		"queue_slash_queued":         msgQueueSlashQueued,
		"queue_steer_queued":         msgQueueSteerQueued,
		"queue_steer_missed":         msgQueueSteerMissed,
		"queue_steer_dropped":        msgQueueSteerDropped,
		"queue_steer_taken_late":     msgQueueSteerTakenLate,
		"queue_steer_cancelled":      msgQueueSteerCancelled + "「整理日志」",
		"queue_unknown_sent":         msgQueueUnknownSent,
		"queue_unknown_notice":       msgQueueUnknownNotice,
		"queue_wake_failed":          msgQueueWakeFailed,
		"queue_session_gone":         msgQueueSessionGone,
		"queue_session_off":          msgQueueSessionOff,
		"queue_no_release":           msgQueueNoRelease,
		"queue_failed":               fmt.Sprintf(msgQueueFailedFmt, msgQueueWakeFailed),
		"queue_failed_unknown":       fmt.Sprintf(msgQueueFailedFmt, userMessage(errors.New("x"))),
		"queue_cancelled":            msgQueueCancelled + "「整理日志」、「[图片]」",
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

// SetQueueVerifyGraceForTest sets how long a head being sent at a restart
// waits for the holder's replay, and returns a function restoring it.
func SetQueueVerifyGraceForTest(d time.Duration) func() {
	old := queueVerifyGrace
	queueVerifyGrace = d
	return func() { queueVerifyGrace = old }
}

// SetIdleWaitPollForTest sets how often WaitIdleForRestart looks again.
func SetIdleWaitPollForTest(d time.Duration) func() {
	old := idleWaitPoll
	idleWaitPoll = d
	return func() { idleWaitPoll = old }
}

// FailQueueWritesForTest makes every write of a queue file fail until it is
// called with false.
func FailQueueWritesForTest(fail bool) { testFailQueueWrites.Store(fail) }

// FailTurnLogWritesForTest makes every rewrite of a turns.jsonl fail until
// it is called with false.
func FailTurnLogWritesForTest(fail bool) { testFailTurnLogWrites.Store(fail) }

// CancelRefusalTextForTest is the text the App gets when the adapter answers
// a Cancel on a card of kind with err.
func CancelRefusalTextForTest(kind runtime.InteractionKind, err error) string {
	return userMessage(cancelRefusal(nil, kind, err))
}

// SetReloadBacklogForTest sets how many events a reload holds back.
func SetReloadBacklogForTest(n int) func() {
	old := maxReloadBacklog
	maxReloadBacklog = n
	return func() { maxReloadBacklog = old }
}

// SetReloadTimeoutForTest bounds a whole reload after a rewrite.
func SetReloadTimeoutForTest(d time.Duration) func() {
	old, oldRetry := reloadTimeout, reloadRetryTimeout
	reloadTimeout, reloadRetryTimeout = d, min(d, reloadRetryTimeout)
	return func() { reloadTimeout, reloadRetryTimeout = old, oldRetry }
}

// SetPendingPromptForTest sets a session's pending system prompt, as a
// team guide for an agent without AppendSystemPrompt leaves it.
func SetPendingPromptForTest(e *Env, sessionID, prompt string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if s := e.sessions[sessionID]; s != nil {
		s.pendingPrompt = prompt
	}
}
