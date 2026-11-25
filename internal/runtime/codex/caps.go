package codex

import "github.com/YukiagoTpf/bonfire/internal/runtime"

// MinVersion is the oldest app-server release this adapter has been verified against.
const MinVersion = "0.172.0"

// baseCaps is the static baseline for a persistent thread on app-server >= 0.172.0.
//
// AppendSystemPrompt stays false. thread/start accepts baseInstructions and
// developerInstructions, but the 0.172 schema does not say they append. They have
// no description at all, and the surrounding fields are overrides. Sending them
// could replace the user's own instructions, so RuntimeEnv prepends to the first
// user message instead.
func baseCaps() runtime.Caps {
	return runtime.Caps{
		Resume: true,
		Import: true,
		// ReadHistory opens a short app-server with Host.Exec and reads
		// thread/turns/list. It does not normalize rollout files.
		ReadNativeHistory: true,
		Fork:              true,
		IdleRelease:       true,

		Interrupt:            true,
		Steer:                true,
		SteerWithAttachments: true,
		QueueAfterTurn:       true,
		WithdrawQueued:       true,
		BusyDefault:          runtime.WhenSteer,
		Images:               true,
		LiveModelSwitch:      true,
		LiveEffortSwitch:     true,
		LivePermissionSwitch: true,
		// "granular" is only offered by a live session that reported its flags,
		// and a session on a user-defined permissions profile offers only that
		// profile as its sandbox (settings.go). Which mode is the default is
		// Codex's: the session reports it.
		PermissionModes: []string{"untrusted", "on-request", "never"},
		SandboxModes:    []string{"read-only", "workspace-write", "danger-full-access"},

		Compact:            true,
		RewindConversation: true,
		ForkFromTurn:       true,
		TokenUsage:         true,
		ContextWindow:      true,
		StreamText:         true,
		StreamThinking:     true,
		StreamToolOutput:   true,

		Approval:     true,
		Questions:    true,
		Forms:        true,
		PlanFollowUp: true,

		Subagents: true,
	}
}
