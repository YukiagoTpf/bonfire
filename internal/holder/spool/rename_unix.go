//go:build !windows

package spool

import "os"

func renameSpoolFile(from, to string) error { return os.Rename(from, to) }
