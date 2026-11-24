package runtimeenv

import (
	"context"
	"slices"
	"strings"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// DefaultEnvID is the default environment ID of the headless runtime
// environment. Per Decision R5, it MUST NOT reuse "native" so legacy apps do
// not treat it as a herdr environment.
const DefaultEnvID = "runtime"

// DefaultLaunchers returns the five built-in headless runtime launchers
// matching contract v2 §4.2. Users can override them via [[runtime.launchers]]
// in ~/.bonfire/config.toml.
func DefaultLaunchers() []runtime.LauncherConfig {
	return []runtime.LauncherConfig{
		{
			Name:  "claude",
			Agent: runtime.KindClaude,
			Command: []string{
				"claude", "-p",
				"--input-format", "stream-json",
				"--output-format", "stream-json",
				"--verbose",
				"--include-partial-messages",
				"--replay-user-messages",
				"--permission-prompt-tool=stdio",
			},
			Description: "Claude Code (headless)",
		},
		{
			Name:        "codex",
			Agent:       runtime.KindCodex,
			Command:     []string{"codex", "app-server", "--listen", "stdio://"},
			Description: "Codex (headless)",
		},
		{
			Name:        "pi",
			Agent:       runtime.KindPi,
			Command:     []string{"pi", "--mode", "rpc"},
			Description: "Pi (headless)",
		},
		{
			Name:        "agy",
			Agent:       runtime.KindAgy,
			Command:     []string{"agy", "acp"},
			Description: "Agy (ACP)",
		},
		{
			Name:        "grok",
			Agent:       runtime.KindGrok,
			Command:     []string{"grok", "agent", "--no-leader", "stdio"},
			Env:         map[string]string{"GROK_DISABLE_AUTOUPDATER": "1"},
			Description: "Grok (ACP)",
		},
	}
}

// AgentProbeSummary records one launcher/adapter check for `bonfire doctor`.
type AgentProbeSummary struct {
	Launcher runtime.LauncherConfig
	Result   runtime.ProbeResult
	Err      error
}

// ProbeAll runs Adapter.Probe for each configured launcher whose adapter is
// registered. It is strictly passive (never spawns a holder) and returns
// results in launcher order.
func ProbeAll(ctx context.Context, host runtime.Host, adapters []runtime.Adapter, launchers []runtime.LauncherConfig) []AgentProbeSummary {
	byKind := make(map[runtime.Kind]runtime.Adapter, len(adapters))
	for _, ad := range adapters {
		if ad != nil {
			byKind[ad.Kind()] = ad
		}
	}
	if len(launchers) == 0 {
		launchers = DefaultLaunchers()
	}
	out := make([]AgentProbeSummary, 0, len(launchers))
	for _, l := range launchers {
		ad := byKind[l.Agent]
		if ad == nil {
			continue
		}
		res, err := ad.Probe(ctx, host, l)
		if res.MinVersion == "" {
			res.MinVersion = ad.MinVersion()
		}
		redacted := cloneLauncher(l)
		redacted.Env = nil
		out = append(out, AgentProbeSummary{
			Launcher: redacted,
			Result:   res,
			Err:      err,
		})
	}
	return out
}

func cloneLauncher(l runtime.LauncherConfig) runtime.LauncherConfig {
	return runtime.LauncherConfig{
		Name:        l.Name,
		Agent:       l.Agent,
		Command:     slices.Clone(l.Command),
		Env:         cloneMap(l.Env),
		Description: l.Description,
	}
}

// BuildSetupCheck builds a runtime-environment-specific SetupCheck from
// passive Adapter.Probe results without mixing into the herdr environment's
// SetupCheck.
func BuildSetupCheck(probes []AgentProbeSummary, now time.Time) *pb.SetupCheck {
	sc := &pb.SetupCheck{
		CheckedAtMs: now.UnixMilli(),
		HerdrOk:     true, // headless runtime does not depend on herdr
	}
	for _, p := range probes {
		name := p.Launcher.Name
		if name == "" {
			name = string(p.Launcher.Agent)
		}
		if p.Err != nil {
			sc.Agents = append(sc.Agents, &pb.AgentSetup{
				Name: string(p.Launcher.Agent),
			})
			sc.Notes = append(sc.Notes, "runtime:"+name+": probe failed: "+p.Err.Error())
			continue
		}
		res := p.Result
		sc.Agents = append(sc.Agents, &pb.AgentSetup{
			Name:    string(p.Launcher.Agent),
			Found:   res.Found,
			Version: res.Version,
			HooksOk: res.OK,
		})
		if res.Found && !res.OK {
			detail := strings.TrimSpace(res.Version)
			if res.MinVersion != "" && detail != "" {
				detail += " (requires >= " + res.MinVersion + ")"
			} else if detail == "" {
				detail = "version check failed"
			}
			if len(res.Notes) > 0 {
				detail += "; " + strings.Join(res.Notes, "; ")
			}
			line := "runtime:" + name + ": " + detail
			if res.MinVersion != "" {
				line += "; fix: upgrade " + string(p.Launcher.Agent) + " to " + res.MinVersion + " or newer"
			}
			sc.Notes = append(sc.Notes, line)
		}
	}
	return sc
}
