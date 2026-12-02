package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	"github.com/YukiagoTpf/bonfire/internal/sysproc"
	"golang.org/x/sys/unix"
)

func TestHerdrProcessSurvivesParent(t *testing.T) {
	root, err := os.MkdirTemp("", "bonfire-herdr-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	fake := filepath.Join(root, "fake herdr")
	wrapper := "#!/bin/sh\nexec \"$TEST_HERDR_BINARY\" -test.run='^TestHerdrProcessHelper$' -- \"$@\"\n"
	if err := os.WriteFile(fake, []byte(wrapper), 0o700); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(root, "isolated.sock")
	t.Cleanup(func() {
		// Only the fake server can listen here. Ask it to exit without
		// sending signals, even if an assertion failed.
		conn, err := net.DialTimeout("unix", socket, time.Second)
		if err == nil {
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(time.Second))
			_, _ = fmt.Fprintln(conn, `{"method":"test.stop"}`)
			var ack any
			if err := json.NewDecoder(conn).Decode(&ack); err != nil {
				t.Errorf("fake server did not acknowledge stop: %v", err)
			}
		}
	})
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "-test.run=^TestHerdrProcessHelper$", "--", "parent", fake, socket)
	sysproc.HideWindow(cmd)
	cmd.Env = append(os.Environ(), "TEST_HERDR_BINARY="+binary, "TEST_HERDR_HELPER=1", "SHELL=", "INVOCATION_ID=", "GORACE=atexit_sleep_ms=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("temporary parent: %v\n%s", err, out)
	}
	// The helper reported readiness and exited. Its detached child still
	// answers at the explicitly configured socket.
	pong, err := herdr.New(socket).Ping(ctx)
	if err != nil || pong.Version != "0.9.5" {
		t.Fatalf("ping after parent exited: %v, %v", pong, err)
	}
	log := herdrLogTail(filepath.Join(root, herdrLogName))
	if !strings.Contains(log, "fake server in its own session") {
		t.Fatalf("log after parent exit: %q", log)
	}
	t.Log("fake herdr answered at its custom socket after its parent exited")
}

func TestHerdrProcessHelper(t *testing.T) {
	if os.Getenv("TEST_HERDR_HELPER") != "1" {
		return
	}
	args := os.Args[3:]
	switch args[0] {
	case "parent":
		binary, socket := args[1], args[2]
		cfg := &Config{HerdrPath: binary, HerdrSocket: socket}
		s := newHerdrStarter(cfg, herdr.New(socket), NewEnv("test", nil, nil, nil), filepath.Join(filepath.Dir(socket), herdrLogName))
		s.life = t.Context()
		if err := s.Ensure(t.Context()); err != nil {
			t.Fatal(err)
		}
	case "--version":
		fmt.Println("herdr 0.9.5")
	case "server":
		socket := os.Getenv("HERDR_SOCKET_PATH")
		if socket == "" {
			t.Fatal("server started without a custom socket")
		}
		if sid, err := unix.Getsid(0); err != nil || sid != os.Getpid() {
			t.Fatalf("server did not start in its own session: sid=%d err=%v", sid, err)
		}
		fmt.Fprintln(os.Stderr, "fake server in its own session")
		serveFakeHerdr(t, socket)
	default:
		t.Fatalf("bad helper arguments: %v", args)
	}
}

func serveFakeHerdr(t *testing.T, socket string) {
	t.Helper()
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	// The helper also exits on its own if the test runner is interrupted.
	timeout := time.AfterFunc(20*time.Second, func() { l.Close() })
	defer timeout.Stop()
	for {
		conn, err := l.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		_ = conn.SetDeadline(time.Now().Add(time.Second))
		var req struct{ ID, Method string }
		err = json.NewDecoder(conn).Decode(&req)
		if err == nil {
			switch req.Method {
			case "ping":
				_, _ = fmt.Fprintf(conn, `{"id":%q,"result":{"type":"pong","version":"0.9.5"}}`+"\n", req.ID)
			case "test.stop":
				_ = l.Close()
				_, _ = fmt.Fprintln(conn, `{"stopped":true}`)
				conn.Close()
				return
			}
		}
		conn.Close()
	}
}
