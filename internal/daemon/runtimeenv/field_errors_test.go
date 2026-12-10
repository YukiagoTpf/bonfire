package runtimeenv

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

type fieldProbeAdapter struct {
	runtime.Adapter
	fastDone chan struct{}
}

func (fieldProbeAdapter) Kind() runtime.Kind { return runtime.KindAgy }
func (fieldProbeAdapter) MinVersion() string { return "1.0.0" }

func (a fieldProbeAdapter) Probe(ctx context.Context, _ runtime.Host, l runtime.LauncherConfig) (runtime.ProbeResult, error) {
	if l.Name == "slow" {
		<-ctx.Done()
	}
	if err := ctx.Err(); err != nil {
		return runtime.ProbeResult{Found: true, Notes: []string{err.Error()}}, nil
	}
	close(a.fastDone)
	return runtime.ProbeResult{Found: true, OK: true, Version: "1.5.0"}, nil
}

func TestSlowRuntimeProbeDoesNotConsumeOtherLaunchersBudget(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// The fast launcher must finish while the slow launcher is still running.
	fastDone := make(chan struct{})
	ad := fieldProbeAdapter{fastDone: fastDone}
	results := make(chan []AgentProbeSummary, 1)
	go func() {
		results <- ProbeAll(ctx, nil, []runtime.Adapter{ad}, []runtime.LauncherConfig{
			{Name: "slow", Agent: runtime.KindAgy}, {Name: "fast", Agent: runtime.KindAgy},
		})
	}()
	select {
	case <-fastDone:
	case <-time.After(time.Second):
		t.Error("slow launcher prevented the fast launcher from probing")
	}
	cancel()
	probes := <-results
	if len(probes) != 2 || probes[0].Launcher.Name != "slow" || probes[1].Launcher.Name != "fast" || !probes[1].Result.OK {
		t.Fatalf("unexpected probe results: %+v", probes)
	}
}

func TestRuntimeSetupDoesNotRecommendUpgradeWithoutVersion(t *testing.T) {
	check := BuildSetupCheck([]AgentProbeSummary{{
		Launcher: runtime.LauncherConfig{Name: "agy", Agent: runtime.KindAgy},
		Result:   runtime.ProbeResult{Found: true, MinVersion: "1.0.0", Notes: []string{context.DeadlineExceeded.Error()}},
	}}, time.Now())
	if len(check.Notes) != 1 || strings.Contains(check.Notes[0], "升级") || strings.Contains(check.Notes[0], context.DeadlineExceeded.Error()) || !strings.Contains(check.Notes[0], "bonfire doctor") {
		t.Fatalf("misleading version-probe diagnosis: %q", check.Notes)
	}
}
