//go:build !windows

package spool

import "os"

func openSpoolFile(path string, flag int, perm os.FileMode) (*os.File, error) {
	return os.OpenFile(path, flag, perm)
}
