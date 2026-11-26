package discovery

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A holder.json written before holders recorded the agent's start record
// still loads; the agent identity is simply absent.
func TestLoadLegacyMetadataWithoutAgentIdentity(t *testing.T) {
	dir := t.TempDir()
	legacy := `{"holder_id":"h1","pid":100,"agent_pid":101,"socket":"/tmp/h1.sock",` +
		`"protocol_version":1,"started_at":"2026-11-20T10:00:00Z",` +
		`"process_started_at":"2026-11-20T10:00:00Z","status":"running","config":{"command":["x"]}}`
	if err := os.WriteFile(Path(dir), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	metadata, err := Load(Path(dir))
	if err != nil {
		t.Fatal(err)
	}
	if metadata.AgentPID != 101 || !metadata.AgentProcessStartedAt.IsZero() || metadata.AgentProcessStartID != "" {
		t.Fatalf("legacy metadata: %+v", metadata)
	}
}

func TestAgentIdentityRoundTripsAndClears(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "s")
	started := time.Date(2026, 11, 25, 8, 0, 0, 123456789, time.UTC)
	in := Metadata{
		HolderID: "h2", PID: 200, AgentPID: 201, Socket: "/tmp/h2.sock", Status: StatusRunning,
		AgentProcessStartedAt: started, AgentProcessStartID: "linux-stat:42",
	}
	if err := Write(Path(dir), in); err != nil {
		t.Fatal(err)
	}
	out, err := Load(Path(dir))
	if err != nil {
		t.Fatal(err)
	}
	if !out.AgentProcessStartedAt.Equal(started) || out.AgentProcessStartID != "linux-stat:42" {
		t.Fatalf("agent identity not kept: %+v", out)
	}
	out.ClearAgent()
	if out.AgentPID != 0 || !out.AgentProcessStartedAt.IsZero() || out.AgentProcessStartID != "" {
		t.Fatalf("ClearAgent left %+v", out)
	}
	raw, err := os.ReadFile(Path(dir))
	if err != nil {
		t.Fatal(err)
	}
	cleared := filepath.Join(t.TempDir(), "c")
	if err := Write(Path(cleared), out); err != nil {
		t.Fatal(err)
	}
	rawCleared, _ := os.ReadFile(Path(cleared))
	if len(rawCleared) >= len(raw) {
		t.Fatalf("cleared metadata still writes the agent identity:\n%s", rawCleared)
	}
}

// Scan reports a dead "running" holder as terminated without its agent,
// identity included.
func TestScanDeadHolderDropsAgentIdentity(t *testing.T) {
	root := shortTestRoot(t)
	sessionDir := filepath.Join(root, "dead")
	if err := Write(Path(sessionDir), Metadata{
		HolderID: "dead", PID: 1 << 30, AgentPID: 1 << 30,
		AgentProcessStartedAt: time.Now().UTC(), AgentProcessStartID: "linux-stat:7",
		Socket: filepath.Join(sessionDir, "holder.sock"), Status: StatusRunning,
	}); err != nil {
		t.Fatal(err)
	}
	writeSpool(t, sessionDir)
	entries, _, err := ScanWithIssues(root)
	if err != nil || len(entries) != 1 {
		t.Fatalf("scan: %+v %v", entries, err)
	}
	metadata := entries[0].Metadata
	if metadata.AgentPID != 0 || !metadata.AgentProcessStartedAt.IsZero() || metadata.AgentProcessStartID != "" {
		t.Fatalf("dead holder kept its agent identity: %+v", metadata)
	}
}
