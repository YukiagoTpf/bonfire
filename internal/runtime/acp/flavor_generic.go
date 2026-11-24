package acp

import (
	"maps"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

type genericFlavor struct {
	baseFlavor
	kind runtime.Kind
}

// NewGenericAdapter creates a pure ACP adapter with zero vendor-specific extensions
// or special cases. If kind is empty, it defaults to runtime.Kind("acp").
func NewGenericAdapter(kind runtime.Kind, opts ...Option) *Adapter {
	if kind == "" {
		kind = runtime.Kind("acp")
	}
	return newAdapter(&genericFlavor{kind: kind}, opts...)
}

func (f *genericFlavor) Kind() runtime.Kind       { return f.kind }
func (f *genericFlavor) MinVersion() string       { return "" }
func (f *genericFlavor) DefaultCommand() []string { return nil }

func (f *genericFlavor) StaticCaps() runtime.Caps {
	return runtime.Caps{
		Resume:               true,
		Import:               false,
		ReadNativeHistory:    false,
		Fork:                 false,
		ForkFromTurn:         false,
		IdleRelease:          true,
		AppendSystemPrompt:   false,
		Interrupt:            true,
		Steer:                false,
		SteerWithAttachments: false,
		QueueAfterTurn:       false,
		WithdrawQueued:       false,
		ClearQueue:           false,
		QueueSendNow:         false,
		Images:               true,
		Files:                true,
		SlashCommands:        true,
		LiveModelSwitch:      false,
		LiveEffortSwitch:     false,
		LivePermissionSwitch: false,
		Compact:              false,
		RewindConversation:   false,
		RewindFiles:          false,
		TokenUsage:           true,
		ContextWindow:        false,
		StreamText:           true,
		StreamThinking:       true,
		StreamToolOutput:     false,
		PromptSuggestion:     false,
		Approval:             true,
		Questions:            false,
		Forms:                true,
		PlanReview:           false,
		PlanFollowUp:         false,
		CustomDialog:         false,
		Subagents:            false,
		SubagentEvents:       false,
		BackgroundTasks:      false,
		StopSingleTask:       false,
		StopAllTasks:         false,
		Workflows:            false,
		ScheduledWake:        false,
		SideQuestion:         false,
	}
}

func (f *genericFlavor) BuildSpawnSpec(req runtime.OpenReq) runtime.LaunchSpec {
	var env map[string]string
	if len(req.Launcher.Env) > 0 {
		env = maps.Clone(req.Launcher.Env)
	}
	return runtime.LaunchSpec{
		Argv: append([]string(nil), req.Launcher.Command...),
		Cwd:  req.Cwd,
		Env:  env,
	}
}

func (f *genericFlavor) RefineCaps(base runtime.Caps, initRes initResult, sessRes sessionSetupResult, _ bool) runtime.Caps {
	caps := base
	if initRes.AgentCapabilities.PromptCapabilities != nil {
		caps.Images = initRes.AgentCapabilities.PromptCapabilities.Image
		caps.Files = initRes.AgentCapabilities.PromptCapabilities.EmbeddedContext
	}
	sc := initRes.AgentCapabilities.sessionCaps()
	if sc != nil {
		caps.Resume = sc.Resume != nil || initRes.AgentCapabilities.canLoad()
	} else {
		caps.Resume = initRes.AgentCapabilities.canLoad()
	}
	// Keep Import/ReadNativeHistory/Fork honest with Adapter.ListSessions/ReadHistory/Fork.
	caps.Import = false
	caps.ReadNativeHistory = false
	caps.Fork = false
	caps.LiveModelSwitch = false
	for _, opt := range sessRes.ConfigOptions {
		switch opt.Category {
		case "model":
			caps.LiveModelSwitch = true
		case "thought_level":
			caps.LiveEffortSwitch = true
		case "mode":
			caps.LivePermissionSwitch = true
			if len(opt.Options) > 0 {
				modes := make([]string, 0, len(opt.Options))
				for _, v := range opt.Options {
					modes = append(modes, v.Value)
				}
				caps.PermissionModes = modes
			}
		}
	}
	if sessRes.Models != nil && len(sessRes.Models.AvailableModels) > 0 {
		caps.LiveModelSwitch = true
	}
	if sessRes.Modes != nil && len(sessRes.Modes.AvailableModes) > 0 {
		caps.LivePermissionSwitch = true
		modes := make([]string, 0, len(sessRes.Modes.AvailableModes))
		for _, m := range sessRes.Modes.AvailableModes {
			modes = append(modes, m.ID)
		}
		caps.PermissionModes = modes
	}
	return caps
}
