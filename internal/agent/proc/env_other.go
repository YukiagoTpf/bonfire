//go:build !darwin && !linux

package proc

import "errors"

// environ is not read here (Windows keeps it in the process's own memory).
func environ(int) ([]string, error) { return nil, errors.ErrUnsupported }
