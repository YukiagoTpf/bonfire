package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/hub"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestProjectsCLIChild(t *testing.T) {
	i := slices.Index(os.Args, "--")
	if i < 0 || os.Getenv("FIRELINK_TEST_PROJECTS_CLI") != "1" {
		return
	}
	os.Args = append([]string{"firelink"}, os.Args[i+1:]...)
	main()
}

func TestProjectsUnsplitRequiresStoppedHub(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.toml")
	const config = "listen = \"127.0.0.1:0\"\ndata_dir = \"data\"\n[tls]\nmode = \"off\"\n[update]\ncheck = false\n"
	if err := os.WriteFile(cfg, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BONFIRE_HOME", dir)
	dataDir := filepath.Join(dir, "data")
	if err := os.Mkdir(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dataDir, "hub.db")
	original := &pb.Project{
		Id: "old", Name: "App", Keys: []string{"example.com/team/app"},
		Locations: []*pb.ProjectLocation{
			{MachineId: "machine", EnvId: "native", Dir: "/first"},
			{MachineId: "machine", EnvId: "native", Dir: "/second"},
		},
	}
	legacy, err := hub.OpenStore(file)
	if err != nil {
		t.Fatal(err)
	}
	_, err = legacy.Put([]hub.Change{{Kind: "project", Key: original.Id, Msg: original}})
	legacy.Close()
	if err != nil {
		t.Fatal(err)
	}
	command := func(ctx context.Context, args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=^TestProjectsCLIChild$", "--", "-config", cfg}, args...)...)
		cmd.Env = append(os.Environ(), "FIRELINK_TEST_PROJECTS_CLI=1")
		return cmd
	}
	serverCtx, stop := context.WithCancel(t.Context())
	server := command(serverCtx, "serve")
	logPath := filepath.Join(dir, "serve.log")
	log, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	server.Stderr = log
	if err := server.Start(); err != nil {
		stop()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stop()
		if server.ProcessState == nil {
			_ = server.Wait()
		}
	})
	deadline := time.Now().Add(10 * time.Second)
	for {
		data, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte("firelink serving")) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("fixture hub did not start: %s", data)
		}
		time.Sleep(20 * time.Millisecond)
	}
	run := func(args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		out, err := command(ctx, args...).CombinedOutput()
		return string(out), err
	}
	if out, err := run("projects", "unsplit"); err == nil || !strings.Contains(out, "lock the hub data directory") {
		t.Fatalf("live unsplit: %v, %s", err, out)
	}
	if out, err := run("devices"); err != nil {
		t.Fatalf("online devices: %v, %s", err, out)
	}
	stop()
	_ = server.Wait()
	readProjects := func() []hub.Object {
		t.Helper()
		store, err := hub.OpenStore(file)
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close()
		projects, err := store.Load("project")
		if err != nil {
			t.Fatal(err)
		}
		return projects
	}
	migrated := readProjects()
	if len(migrated) != 1 || migrated[0].Key != original.Id {
		t.Fatalf("serve did not retain one project for the original: %v", migrated)
	}
	folder := new(pb.Project)
	if err := proto.Unmarshal(migrated[0].Data, folder); err != nil || len(folder.Locations) != 1 || folder.Locations[0].Dir != "/first" {
		t.Fatalf("migrated folder: %v, %v", folder, err)
	}
	if out, err := run("projects", "unsplit"); err != nil {
		t.Fatalf("offline unsplit: %v, %s", err, out)
	}
	projects := readProjects()
	if len(projects) != 1 || projects[0].Key != original.Id {
		t.Fatal("wrong project set after offline undo", projects)
	}
	p := new(pb.Project)
	if err := proto.Unmarshal(projects[0].Data, p); err != nil {
		t.Fatal(err)
	}
	p.Rev = original.Rev
	if !proto.Equal(original, p) {
		t.Fatalf("offline undo restored %v, want %v", p, original)
	}
}
