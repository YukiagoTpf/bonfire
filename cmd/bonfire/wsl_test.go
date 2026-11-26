package main

import (
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/daemon"
	"github.com/YukiagoTpf/bonfire/internal/holder/holderbin"
	holderprotocol "github.com/YukiagoTpf/bonfire/internal/holder/protocol"
)

// Inside WSL the environment's start removes the holder builds of older
// protocol majors the Windows daemon copied in before.
func TestEnvRemovesOldHolders(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(bin, holderbin.InstalledName(holderprotocol.Version, runtime.GOOS))
	old := filepath.Join(bin, holderbin.InstalledName(holderprotocol.Version-1, runtime.GOOS))
	for _, path := range []string{current, old} {
		if err := os.WriteFile(path, []byte("holder"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	removeOldHolders(home, slog.New(slog.DiscardHandler))
	if _, err := os.Stat(current); err != nil {
		t.Fatalf("the current holder went: %v", err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("the old holder stays: %v", err)
	}
}

// A holder that does not go into the distribution does not stop
// `bonfire wsl install`: the distribution is still followed.
func TestWSLInstallFollowsWithoutTheHolder(t *testing.T) {
	home := t.TempDir()
	dir := t.TempDir()
	bin := filepath.Join(dir, "bonfire-linux")
	if err := os.WriteFile(bin, []byte("\x7fELF linux bonfire"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "holder-linux"), []byte("\x7fELF linux holder"), 0o755); err != nil {
		t.Fatal(err)
	}
	var ran []string
	original := runWSL
	t.Cleanup(func() { runWSL = original })
	runWSL = func(cmd *exec.Cmd) ([]byte, error) {
		script := cmd.Args[len(cmd.Args)-1]
		switch {
		case script == daemon.WSLHolderInstallScript():
			ran = append(ran, "holder")
			return []byte("this holder build does not speak holder protocol 1"), errors.New("exit status 1")
		case script == daemon.WSLInstallScript:
			ran = append(ran, "bonfire")
		default:
			ran = append(ran, "check")
			if strings.Contains(script, "bonfire-holder-") {
				t.Errorf("the check runs a holder that was not installed: %q", script)
			}
		}
		return []byte("bonfire dev\n/usr/bin/herdr\n"), nil
	}
	if err := wslInstall(home, []string{"-bin", bin, "Ubuntu"}); err != nil {
		t.Fatalf("wsl install failed over the holder: %v", err)
	}
	if strings.Join(ran, ",") != "bonfire,holder,check" {
		t.Fatalf("ran %v", ran)
	}
	followed, err := daemon.WSLFollowed(home)
	if err != nil || !slices.Contains(followed, "Ubuntu") {
		t.Fatalf("followed %v, %v", followed, err)
	}
}
