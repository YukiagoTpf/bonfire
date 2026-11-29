package runtimeenv_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

func TestPluginMCPRuntimeRolesAndCleanup(t *testing.T) {
	for _, tt := range []struct {
		name string
		kind runtime.Kind
		role pb.SessionRole
		want bool
	}{
		{"fire keeper", runtime.KindClaude, pb.SessionRole_SESSION_ROLE_FIRE_KEEPER, true},
		{"solo", runtime.KindClaude, pb.SessionRole_SESSION_ROLE_UNSPECIFIED, false},
		{"pi fire keeper", runtime.KindPi, pb.SessionRole_SESSION_ROLE_FIRE_KEEPER, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ad := newFakeAdapter(tt.kind)
			home := t.TempDir()
			var created string
			e := startLedgerEnv(t, runtimeenv.Config{
				HomeDir: home, Holders: newFakeHolderManager(), Adapters: []runtime.Adapter{ad},
				PrepareMCP: func(_ context.Context, role pb.SessionRole, dir string) *runtime.MCPConfig {
					if role != tt.role {
						t.Fatalf("runtime provided role %v, want %v", role, tt.role)
					}
					if role != pb.SessionRole_SESSION_ROLE_FIRE_KEEPER {
						return nil
					}
					if err := os.MkdirAll(dir, 0o700); err != nil {
						t.Fatal(err)
					}
					created = filepath.Join(dir, "open-test")
					if err := os.Mkdir(created, 0o700); err != nil {
						t.Fatal(err)
					}
					return &runtime.MCPConfig{Dir: created, Servers: []runtime.MCPServer{{Name: "notes", Command: "/home/me/bin/bonfire"}}}
				},
			}, nil)
			s := startLedgerSession(t, e, &pb.StartSession{Launcher: string(tt.kind), Role: tt.role, Cwd: home})
			ad.mu.Lock()
			req := ad.lastOpenReq
			ad.mu.Unlock()
			if (req.MCP != nil) != tt.want {
				t.Fatalf("adapter received MCP config %v", req.MCP)
			}
			if tt.want {
				if _, err := e.HandleRequest(t.Context(), &pb.Envelope{Body: &pb.Envelope_EndSession{
					EndSession: &pb.EndSession{Session: s.Ref, Force: true},
				}}); err != nil {
					t.Fatal(err)
				}
			}
			if created != "" {
				deadline := time.Now().Add(2 * time.Second)
				for {
					_, err := os.Stat(created)
					if os.IsNotExist(err) {
						break
					}
					if err != nil || time.Now().After(deadline) {
						t.Fatalf("private MCP files still present: %v", err)
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
		})
	}
}
