package daemon

import (
	"context"
	"os/exec"
	"time"
)

// inputIdle asks IOKit through ioreg: no cgo, and it needs no permission.
func inputIdle(ctx context.Context) (time.Duration, bool) {
	out, err := exec.CommandContext(ctx, "/usr/sbin/ioreg", "-c", "IOHIDSystem", "-r", "-d", "1", "-k", "HIDIdleTime").Output()
	if err != nil {
		return 0, false
	}
	return parseHIDIdle(string(out))
}
