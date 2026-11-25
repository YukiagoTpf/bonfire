//go:build !windows

package holder

import "os"

func claimMetadata(from, to string) error { return os.Rename(from, to) }
