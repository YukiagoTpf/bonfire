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
		// ReadHistory does not normalize rollout files. Live rewind reloads
		// items with thread/turns/list. Passive history waits for Host.Exec.
		ReadNativeHistory: false,
		Fork:              true,
		IdleRelease:       true,

		Interrupt:        true,
		Steer:            true,
		QueueAfterTurn:   true,
		WithdrawQueued:   true,
		BusyDefault:      runtime.WhenSteer,
		Images:           true,
		LiveModelSwitch:  true,
		LiveEffortSwitch: true,
		// on-request and granular exist in the schema and were not exercised.
		PermissionModes: []string{"untrusted", "never"},
		SandboxModes:    []string{"read-only", "workspace-write", "danger-full-access"},

		Compact:            true,
		RewindConversation: true,
		TokenUsage:         true,
		ContextWindow:      true,
		StreamText:         true,

		Approval:     true,
		Questions:    true,
		Forms:        true,
		PlanFollowUp: true,

		Subagents: true,
	}
}
