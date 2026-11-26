//go:build !darwin && !linux && !windows

package process

import "context"

func launchPlatform(ctx context.Context, config Config) error {
	return startDetached(ctx, config)
}
