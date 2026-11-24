package main

import (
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
	if err := installHolderBeside(home, bonfire, "linux", "amd64"); err != nil {
		t.Fatal(err)
	}
	installed := filepath.Join(home, "bin", "bonfire-holder-1")
	if data, err := os.ReadFile(installed); err != nil || string(data) != "holder" {
		t.Fatalf("installed holder %q: %v", data, err)
	}
}
