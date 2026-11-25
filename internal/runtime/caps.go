package runtime

import "time"

// Caps declares what an adapter (static) or live runner (post-handshake) actually supports.
// Zero value means "none supported". Upper layers and clients read Caps, never Kind().
//
// Any field added here MUST be mirrored in proto AgentCaps and mapped in
// internal/protocol/runtimecaps.go (enforced by reflection tests). Wire fields on
// proto AgentCaps owned by RuntimeEnv (queue_after_turn, withdraw_queued, clear_queue,
// queue_send_now, busy_default) are populated by RuntimeEnv via
// protocol.RuntimeEnvCapsToProto rather than declared by adapters.
type Caps struct {
	// Session lifecycle
	Resume            bool `json:"resume"`
	Import            bool `json:"import"`              // ListSessions
	ReadNativeHistory bool `json:"read_native_history"` // ReadHistory for import / terminal catch-up
	Fork              bool `json:"fork"`                // fork from latest
	ForkFromTurn      bool `json:"fork_from_turn"`      // fork from arbitrary turn
	// IdleRelease reports whether the underlying process can exit while idle and resume
	// seamlessly without losing work. Adapters MUST declare IdleRelease = false when they
	// cannot reliably detect whether the agent still has active scheduled wakes or
	// background tasks (e.g. Grok, Agy).
	IdleRelease        bool `json:"idle_release"`
	AppendSystemPrompt bool `json:"append_system_prompt"`

	// Turn and busy-time delivery.
	// After-turn queueing (queue_after_turn, withdraw_queued, clear_queue), the uniform
	// "after_turn" busy default, and "send now" (promoted to WhenSteer when Steer is true)
	// are owned by RuntimeEnv rather than declared by adapters.
	Interrupt            bool `json:"interrupt"`
	Steer                bool `json:"steer"`                  // supports Send(WhenSteer)
	SteerWithAttachments bool `json:"steer_with_attachments"` // attachments allowed with WhenSteer
	Images               bool `json:"images"`                 // native image prompts (check Model.SupportsImage too)
	Files                bool `json:"files"`                  // native file/embedded-context attachments
	SlashCommands        bool `json:"slash_commands"`         // advertises/executes protocol slash commands

	// Settings
	LiveModelSwitch      bool `json:"live_model_switch"`
	LiveEffortSwitch     bool `json:"live_effort_switch"`
	LivePermissionSwitch bool `json:"live_permission_switch"`
	// PermissionModes lists native permission/approval mode names offered by this agent;
	// empty means no permission mode UI (e.g. Pi).
	PermissionModes []string `json:"permission_modes,omitempty"`
	// SandboxModes lists native sandbox modes for agents with a separate sandbox axis (Codex);
	// empty otherwise.
	SandboxModes []string `json:"sandbox_modes,omitempty"`

	// History and context
	Compact            bool `json:"compact"`
	RewindConversation bool `json:"rewind_conversation"`
	RewindFiles        bool `json:"rewind_files"`
	TokenUsage         bool `json:"token_usage"`
	ContextWindow      bool `json:"context_window"`

	// Streaming
	StreamText       bool `json:"stream_text"`
	StreamThinking   bool `json:"stream_thinking"`
	StreamToolOutput bool `json:"stream_tool_output"`
	PromptSuggestion bool `json:"prompt_suggestion"`

	// Interactions
	Approval     bool `json:"approval"`       // PermissionReq with agent-supplied Options
	Questions    bool `json:"questions"`      // structured AskUserQuestion / requestUserInput
	Forms        bool `json:"forms"`          // JSON Schema form elicitation (Agy elicitation/create)
	PlanReview   bool `json:"plan_review"`    // native plan approval gate (Claude ExitPlanMode, Grok _x.ai/exit_plan_mode)
	PlanFollowUp bool `json:"plan_follow_up"` // post-plan "Implement this plan?" action button (Codex: switch to default + send)
	CustomDialog bool `json:"custom_dialog"`  // extension-driven select/confirm/input/editor (Pi)

	// Native agent features (redesign §4.5: never hidden or stripped)
	Subagents       bool `json:"subagents"`        // agent spawns native subagents
	SubagentEvents  bool `json:"subagent_events"`  // true when subagent inner events are visible on wire (false for Agy)
	BackgroundTasks bool `json:"background_tasks"` // agent runs background shell/tasks/monitors
	StopSingleTask  bool `json:"stop_single_task"` // stop one task by id
	StopAllTasks    bool `json:"stop_all_tasks"`   // stop all tasks at once
	Workflows       bool `json:"workflows"`        // structured workflow progress events (Claude)
	ScheduledWake   bool `json:"scheduled_wake"`   // /loop, /schedule, monitor wakeups
	SideQuestion    bool `json:"side_question"`    // /btw side_question (Claude)

	// WatchdogTimeout is an optional silent-turn watchdog duration declared by a flavor.
	// Zero disables the watchdog. Exceeding it marks the turn uncertain, NEVER completed.
	WatchdogTimeout time.Duration `json:"watchdog_timeout,omitempty"`
}

// SupportsWhen reports whether these adapter capabilities allow sending a turn with w.
// After-turn queueing is owned by RuntimeEnv rather than Runner.Send.
func (c Caps) SupportsWhen(w TurnWhen) bool {
	switch w {
	case "", WhenNowIfIdle:
		return true
	case WhenSteer:
		return c.Steer
	default:
		return false
	}
}
