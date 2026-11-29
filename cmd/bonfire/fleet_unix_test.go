//go:build !windows

package main

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/daemon"
)

func TestFleetCommandWithSessionToken(t *testing.T) {
	for _, tt := range []struct {
		name      string
		response  string
		args      []string
		want      string
		forbidden string
		wantError bool
	}{
		{"Fire Keeper", `{"reply":{"ledgerFleet":{"full":true,"projects":[{"id":"project-one","name":"Parser"}]}}}`, nil,
			"project project-one  Parser", "not paired", false},
		{"other session", `{"error":"only Fire Keeper may read the local fleet as an agent","error_code":"forbidden"}`, nil,
			"not paired", "only Fire Keeper", true},
		{"other session with watch", `{"error":"only Fire Keeper may read the local fleet as an agent","error_code":"forbidden"}`, []string{"-watch"},
			"not paired", "flag provided but not defined", true},
		{"other hub error", `{"error":"hub is busy","error_code":"internal"}`, nil,
			"hub is busy", "not paired", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir, err := os.MkdirTemp("/tmp", "bonfire-fleet-test-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.RemoveAll(dir) })
			path := filepath.Join(dir, "daemon.sock")
			listener, err := net.Listen("unix", path)
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- answerFleetTestRequest(listener, tt.response) }()
			t.Cleanup(func() { listener.Close() })

			args := append([]string{"-test.run=^TestFleetCommandProcess$", "--"}, tt.args...)
			cmd := exec.CommandContext(t.Context(), os.Args[0], args...)
			cmd.Env = append(os.Environ(), "BONFIRE_TEST_FLEET=1", "BONFIRE_HOME="+dir,
				"BONFIRE_SOCKET="+path, "BONFIRE_SESSION_TOKEN=test-token")
			out, err := cmd.CombinedOutput()
			if (err != nil) != tt.wantError || !strings.Contains(string(out), tt.want) || strings.Contains(string(out), tt.forbidden) {
				t.Fatalf("fleet output = %q, error = %v", out, err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func answerFleetTestRequest(listener net.Listener, response string) error {
	conn, err := listener.Accept()
	if err != nil {
		return err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	var req daemon.TeamLocalRequest
	if err := json.NewDecoder(conn).Decode(&req); err != nil {
		return err
	}
	var op struct {
		Ledger struct{ Fleet bool }
	}
	if err := json.Unmarshal(req.Op, &op); err != nil {
		return err
	}
	if req.Kind != "team" || req.SessionToken != "test-token" || !op.Ledger.Fleet {
		return fmt.Errorf("unexpected fleet request: %s", req.Op)
	}
	_, err = fmt.Fprintln(conn, response)
	return err
}

func TestFleetCommandProcess(t *testing.T) {
	if os.Getenv("BONFIRE_TEST_FLEET") == "1" {
		os.Args = append([]string{"bonfire", "fleet"}, os.Args[3:]...)
		main()
	}
}
