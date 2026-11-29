package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func statusTestHome(t *testing.T) string {
	t.Helper()
	dir := ""
	if runtime.GOOS != "windows" {
		dir = "/tmp"
	}
	root, err := os.MkdirTemp(dir, "bf-status-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	return filepath.Join(root, "bonfire")
}

func TestDesktopStatusJSONUsesCustomHomeWithoutService(t *testing.T) {
	home := statusTestHome(t)
	t.Setenv("BONFIRE_HOME", home)
	var out bytes.Buffer
	if err := statusCmd([]string{"--json"}, &out); err != nil {
		t.Fatal(err)
	}
	var status desktopStatus
	if err := json.Unmarshal(out.Bytes(), &status); err != nil || status.Home != home || status.State != "unknown" || status.IPCReachable {
		t.Fatalf("unexpected status for a disposable custom home: %v (%+v)", err, status)
	}
	if _, err := os.Lstat(home); !os.IsNotExist(err) {
		t.Fatalf("status created a directory: %v", err)
	}
}

func TestDesktopStatusGuardsServiceActions(t *testing.T) {
	ctx := context.Background()
	home := statusTestHome(t)
	service := func(context.Context, string) serviceState { return serviceAbsent }
	if got := inspectDesktop(ctx, home, service); got.State != "missing" || got.Installed {
		t.Fatalf("fresh home: %+v", got)
	}
	if err := os.MkdirAll(filepath.Dir(desktopBinary(home)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(desktopBinary(home), []byte("existing"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := inspectDesktop(ctx, home, service); got.State != "unknown" || !got.Installed {
		t.Fatalf("orphaned installation: %+v", got)
	}
	if err := installFreshAt(home, service); err == nil {
		t.Fatal("first install accepted an existing home")
	}
	if err := writeDesktopFile(desktopBinary(home), strings.NewReader("replacement"), 0o700); !os.IsExist(err) {
		t.Fatalf("exclusive copy: %v", err)
	}
	if b, _ := os.ReadFile(desktopBinary(home)); string(b) != "existing" {
		t.Fatal("guard changed the existing binary")
	}
	service = func(context.Context, string) serviceState { return serviceStopped }
	if got := inspectDesktop(ctx, home, service); got.State != "stopped" || !got.Installed {
		t.Fatalf("recognised stopped service: %+v", got)
	}
}
