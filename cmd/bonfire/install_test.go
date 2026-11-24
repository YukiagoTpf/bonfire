package main

import (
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
