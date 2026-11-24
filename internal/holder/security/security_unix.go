//go:build !windows

// Package security restricts holder state and sockets to the current user.
package security

import "os"

func MkdirAll(path string) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return err
	}
	return os.Chmod(path, 0o700)
}

func RestrictFile(path string) error {
	return os.Chmod(path, 0o600)
}
