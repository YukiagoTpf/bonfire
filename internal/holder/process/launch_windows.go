//go:build windows

package process

import "context"

func launchPlatform(ctx context.Context, config Config) error {
	return startDetached(ctx, config)
}
