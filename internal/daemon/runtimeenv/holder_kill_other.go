//go:build !linux && !windows

package runtimeenv

import "context"

func stopHolderSystemdScope(context.Context, string) {}
