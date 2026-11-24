//go:build !linux && !windows

package runtimeenv

func stopHolderSystemdScope(string) {}
