//go:build windows

package main

import "os"

// Windows has no resize signal; the size is taken once.
func notifyResize() <-chan os.Signal { return nil }
