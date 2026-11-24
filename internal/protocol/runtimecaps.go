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

// CapsToProto converts a Go runtime.Caps into its protobuf AgentCaps mirror.
// This is the single authoritative mapping; field parity is enforced by reflection tests.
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
		QueueAfterTurn:       c.QueueAfterTurn,
		WithdrawQueued:       c.WithdrawQueued,
		ClearQueue:           c.ClearQueue,
		QueueSendNow:         c.QueueSendNow,
		BusyDefault:          string(c.BusyDefault),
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

// CapsFromProto converts a protobuf AgentCaps back into a Go runtime.Caps.
// A nil input yields the zero Caps.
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
		QueueAfterTurn:       p.GetQueueAfterTurn(),
		WithdrawQueued:       p.GetWithdrawQueued(),
		ClearQueue:           p.GetClearQueue(),
		QueueSendNow:         p.GetQueueSendNow(),
		BusyDefault:          runtime.TurnWhen(p.GetBusyDefault()),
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

// CapsToActions derives the legacy AgentInfo.actions list from structured runtime.Caps
// so existing clients without AgentCaps support remain compatible.
func CapsToActions(c runtime.Caps) []string {
	var actions []string
	if c.QueueSendNow {
		actions = append(actions, ActionQueueSendNow)
	}
	if c.WithdrawQueued {
		actions = append(actions, ActionQueueWithdraw)
	}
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
