//go:build !darwin && !windows

package daemon

import (
	"context"
	"time"
)

// inputIdle is not known here: a server has no one at it, and a Linux
// desktop does not say without its session's help.
func inputIdle(context.Context) (time.Duration, bool) { return 0, false }
