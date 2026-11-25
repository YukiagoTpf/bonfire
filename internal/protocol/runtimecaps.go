package protocol

import (
	"slices"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// Legacy AgentInfo.actions strings populated from runtime.Caps so older clients
// that do not read AgentInfo.caps still expose supported actions.
const (
	ActionQueueSendNow      = "queue.send_now"
	ActionQueueWithdraw     = "queue.withdraw"
	ActionRewind            = "rewind"
	ActionRewindCode        = "rewind.code"
	ActionStopBackground    = "background.stop"
	ActionStopAllBackground = "background.stop_all"
)

// BusyDefaultAfterTurn is the uniform mid-turn delivery default exposed on wire
// AgentCaps and SessionSummary by RuntimeEnv for every agent adapter.
const BusyDefaultAfterTurn = "after_turn"

// CapsToProto converts an adapter's Go runtime.Caps into its protobuf AgentCaps mirror.
// Adapter-declared field parity is enforced by reflection tests. The five RuntimeEnv-owned
// queue fields (queue_after_turn, withdraw_queued, clear_queue, queue_send_now, busy_default)
// are left unset here; use RuntimeEnvCapsToProto when publishing effective session/env caps.
func CapsToProto(c runtime.Caps) *pb.AgentCaps {
	return &pb.AgentCaps{
		Resume:               c.Resume,
		ImportSessions:       c.Import,
		ReadNativeHistory:    c.ReadNativeHistory,
		Fork:                 c.Fork,
		ForkFromTurn:         c.ForkFromTurn,
		IdleRelease:          c.IdleRelease,
		AppendSystemPrompt:   c.AppendSystemPrompt,
		Interrupt:            c.Interrupt,
		Steer:                c.Steer,
		SteerWithAttachments: c.SteerWithAttachments,
		Images:               c.Images,
		Files:                c.Files,
		SlashCommands:        c.SlashCommands,
		LiveModelSwitch:      c.LiveModelSwitch,
		LiveEffortSwitch:     c.LiveEffortSwitch,
		LivePermissionSwitch: c.LivePermissionSwitch,
		PermissionModes:      slices.Clone(c.PermissionModes),
		SandboxModes:         slices.Clone(c.SandboxModes),
		Compact:              c.Compact,
		RewindConversation:   c.RewindConversation,
		RewindFiles:          c.RewindFiles,
		TokenUsage:           c.TokenUsage,
		ContextWindow:        c.ContextWindow,
		StreamText:           c.StreamText,
		StreamThinking:       c.StreamThinking,
		StreamToolOutput:     c.StreamToolOutput,
		PromptSuggestion:     c.PromptSuggestion,
		Approval:             c.Approval,
		Questions:            c.Questions,
		Forms:                c.Forms,
		PlanReview:           c.PlanReview,
		PlanFollowUp:         c.PlanFollowUp,
		CustomDialog:         c.CustomDialog,
		Subagents:            c.Subagents,
		SubagentEvents:       c.SubagentEvents,
		BackgroundTasks:      c.BackgroundTasks,
		StopSingleTask:       c.StopSingleTask,
		StopAllTasks:         c.StopAllTasks,
		Workflows:            c.Workflows,
		ScheduledWake:        c.ScheduledWake,
		SideQuestion:         c.SideQuestion,
		WatchdogTimeoutMs:    c.WatchdogTimeout.Milliseconds(),
	}
}

// RuntimeEnvCapsToProto converts an adapter's runtime.Caps into the effective wire
// AgentCaps advertised by RuntimeEnv, layering RuntimeEnv's local after-turn queue
// capabilities and uniform "after_turn" busy default on top of adapter caps.
func RuntimeEnvCapsToProto(c runtime.Caps) *pb.AgentCaps {
	p := CapsToProto(c)
	p.QueueAfterTurn = true
	p.WithdrawQueued = true
	p.ClearQueue = true
	p.QueueSendNow = c.Steer
	p.BusyDefault = BusyDefaultAfterTurn
	return p
}

// CapsFromProto converts a protobuf AgentCaps back into an adapter's Go runtime.Caps
// (ignoring the five RuntimeEnv-owned queue fields). A nil input yields the zero Caps.
func CapsFromProto(p *pb.AgentCaps) runtime.Caps {
	if p == nil {
		return runtime.Caps{}
	}
	return runtime.Caps{
		Resume:               p.GetResume(),
		Import:               p.GetImportSessions(),
		ReadNativeHistory:    p.GetReadNativeHistory(),
		Fork:                 p.GetFork(),
		ForkFromTurn:         p.GetForkFromTurn(),
		IdleRelease:          p.GetIdleRelease(),
		AppendSystemPrompt:   p.GetAppendSystemPrompt(),
		Interrupt:            p.GetInterrupt(),
		Steer:                p.GetSteer(),
		SteerWithAttachments: p.GetSteerWithAttachments(),
		Images:               p.GetImages(),
		Files:                p.GetFiles(),
		SlashCommands:        p.GetSlashCommands(),
		LiveModelSwitch:      p.GetLiveModelSwitch(),
		LiveEffortSwitch:     p.GetLiveEffortSwitch(),
		LivePermissionSwitch: p.GetLivePermissionSwitch(),
		PermissionModes:      slices.Clone(p.GetPermissionModes()),
		SandboxModes:         slices.Clone(p.GetSandboxModes()),
		Compact:              p.GetCompact(),
		RewindConversation:   p.GetRewindConversation(),
		RewindFiles:          p.GetRewindFiles(),
		TokenUsage:           p.GetTokenUsage(),
		ContextWindow:        p.GetContextWindow(),
		StreamText:           p.GetStreamText(),
		StreamThinking:       p.GetStreamThinking(),
		StreamToolOutput:     p.GetStreamToolOutput(),
		PromptSuggestion:     p.GetPromptSuggestion(),
		Approval:             p.GetApproval(),
		Questions:            p.GetQuestions(),
		Forms:                p.GetForms(),
		PlanReview:           p.GetPlanReview(),
		PlanFollowUp:         p.GetPlanFollowUp(),
		CustomDialog:         p.GetCustomDialog(),
		Subagents:            p.GetSubagents(),
		SubagentEvents:       p.GetSubagentEvents(),
		BackgroundTasks:      p.GetBackgroundTasks(),
		StopSingleTask:       p.GetStopSingleTask(),
		StopAllTasks:         p.GetStopAllTasks(),
		Workflows:            p.GetWorkflows(),
		ScheduledWake:        p.GetScheduledWake(),
		SideQuestion:         p.GetSideQuestion(),
		WatchdogTimeout:      time.Duration(p.GetWatchdogTimeoutMs()) * time.Millisecond,
	}
}

// CapsToActions derives adapter-owned legacy AgentInfo.actions strings from runtime.Caps.
// For RuntimeEnv-managed environments (which add local queue withdrawal and steer-backed
// "send now"), use RuntimeEnvCapsToActions.
func CapsToActions(c runtime.Caps) []string {
	var actions []string
	if c.RewindConversation {
		actions = append(actions, ActionRewind)
	}
	if c.RewindFiles {
		actions = append(actions, ActionRewindCode)
	}
	if c.StopSingleTask {
		actions = append(actions, ActionStopBackground)
	}
	if c.StopAllTasks {
		actions = append(actions, ActionStopAllBackground)
	}
	return actions
}

// RuntimeEnvCapsToActions derives the full legacy AgentInfo.actions list for a
// RuntimeEnv-managed agent, combining RuntimeEnv's local queue actions (withdraw always,
// send_now when c.Steer is true) with adapter-owned actions from CapsToActions.
func RuntimeEnvCapsToActions(c runtime.Caps) []string {
	var actions []string
	if c.Steer {
		actions = append(actions, ActionQueueSendNow)
	}
	actions = append(actions, ActionQueueWithdraw)
	return append(actions, CapsToActions(c)...)
}
