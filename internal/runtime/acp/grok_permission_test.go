package acp

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

func TestGrokResumeReportsExplicitPermissionMode(t *testing.T) {
	for _, mode := range []string{"default", "auto"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			tr := handshakeEntries(grokInitResp, grokNewResp)
			t.Cleanup(func() { _ = tr.Detach() })
			host := runtimetest.NewFakeHost(t)
			var argv []string
			host.OnSpawn = func(_ context.Context, _ string, spec runtime.LaunchSpec) (runtime.SpawnResult, error) {
				argv = spec.Argv
				return runtime.SpawnResult{HolderID: "grok-holder", Transport: tr}, nil
			}
			r, err := NewGrokAdapter().Open(ctx, host, runtime.OpenReq{
				SessionKey:     "test",
				Cwd:            "/home/me/project",
				ResumeNativeID: "grok-sess-1",
				Launcher: runtime.LauncherConfig{Command: []string{
					"grok", "--permission-mode=auto", "agent", "--always-approve", "stdio",
				}},
				Options: runtime.SessionOptions{PermissionMode: mode},
			})
			if err != nil {
				t.Fatal(err)
			}
			evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool {
				_, ok := ev.(runtime.SessionMetaEvent)
				return ok
			})
			meta := evs[len(evs)-1].(runtime.SessionMetaEvent)
			if meta.PermissionMode != mode || r.State().Options.PermissionMode != mode {
				t.Errorf("startup reports mode %q, checkpoint mode %q, want %q", meta.PermissionMode, r.State().Options.PermissionMode, mode)
			}
			wantArgv := []string{"grok", "--permission-mode", mode, "agent", "--no-leader", "stdio"}
			if !slices.Equal(argv, wantArgv) {
				t.Errorf("launch args = %q, want %q", argv, wantArgv)
			}
			if r.Caps().LivePermissionSwitch {
				t.Error("Grok ACP does not support live permission switching")
			}
		})
	}
}
