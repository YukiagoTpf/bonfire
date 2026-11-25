//go:build !windows

package holderbin

import "os"

func replace(source, destination string) error { return os.Rename(source, destination) }
