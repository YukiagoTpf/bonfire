package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLaunchdPlistAbandonsDaemonProcessGroup(t *testing.T) {
	plist := launchdPlist("/tmp/bonfire&", "/tmp/daemon.log", [][2]string{{"PATH", "/bin&"}})
	if !strings.Contains(plist, "<key>AbandonProcessGroup</key><true/>") {
		t.Fatal("launchd plist does not abandon the daemon process group")
	}
	if !strings.Contains(plist, "/tmp/bonfire&amp;") || !strings.Contains(plist, "/bin&amp;") {
		t.Fatal("launchd plist did not escape program or environment")
	}
}

func TestInstallCopiesHolderBesideBonfire(t *testing.T) {
	home := t.TempDir()
	dir := t.TempDir()
	bonfire := filepath.Join(dir, "bonfire")
	holder := filepath.Join(dir, "holder-linux-amd64")
	if err := os.WriteFile(holder, []byte("holder"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := installHolderBeside(home, bonfire, "linux", "amd64", io.Discard); err != nil {
		t.Fatal(err)
	}
	installed := filepath.Join(home, "bin", "bonfire-holder-1")
	if data, err := os.ReadFile(installed); err != nil || string(data) != "holder" {
		t.Fatalf("installed holder %q: %v", data, err)
	}
}

// Removing old holders can fail (here an unreadable session entry stops the
// scan that proves none runs); install still succeeds and says so.
func TestInstallOnlyWarnsWhenOldHoldersStay(t *testing.T) {
	home := t.TempDir()
	dir := t.TempDir()
	bonfire := filepath.Join(dir, "bonfire")
	if err := os.WriteFile(filepath.Join(dir, "holder-linux-amd64"), []byte("holder"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(home, "bin", "bonfire-holder-0")
	broken := filepath.Join(home, "sessions", "broken")
	for _, d := range []string{filepath.Dir(old), broken} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(old, []byte("old holder"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(broken, "holder.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := installHolderBeside(home, bonfire, "linux", "amd64", &out); err != nil {
		t.Fatalf("install failed over old holders: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(home, "bin", "bonfire-holder-1")); err != nil || string(data) != "holder" {
		t.Fatalf("installed holder %q: %v", data, err)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatalf("an old holder was removed without proof that none runs: %v", err)
	}
	if !strings.Contains(out.String(), "old holder builds stay for now") {
		t.Fatalf("no warning: %q", out.String())
	}
}
