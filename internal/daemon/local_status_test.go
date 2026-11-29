package daemon

import (
	"context"
	"os"
	"runtime"
	"strings"
	"testing"
)

func TestLocalStatusIPC(t *testing.T) {
	dir := ""
	if runtime.GOOS != "windows" {
		dir = "/tmp"
	}
	home, err := os.MkdirTemp(dir, "bf-ipc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	server, err := ListenLocal(SocketPath(home), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	server.status = func() LocalStatus {
		return LocalStatus{Version: "test-build", Build: 21, HubID: "hub", Machine: "machine", Agents: &LocalAgentCounts{Working: 2, Waiting: 1}}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); server.Serve(ctx) }()
	defer func() { cancel(); <-done }()
	status, connected, err := ProbeLocalStatus(ctx, home)
	if err != nil || !connected || status.Machine != "machine" || status.Agents == nil || status.Agents.Waiting != 1 || !strings.HasPrefix(status.Version, "test-") {
		t.Fatalf("status RPC: %+v, %t, %v", status, connected, err)
	}
}
