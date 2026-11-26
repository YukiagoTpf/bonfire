//go:build windows

package discovery

import (
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestProcessAliveTreatsAccessDeniedAsAlive(t *testing.T) {
	original := openProcessForLiveness
	openProcessForLiveness = func(uint32, bool, uint32) (windows.Handle, error) {
		return 0, windows.ERROR_ACCESS_DENIED
	}
	t.Cleanup(func() { openProcessForLiveness = original })
	if !processMatches(1234, time.Now(), "") {
		t.Fatal("access denied process was reported dead")
	}
}
