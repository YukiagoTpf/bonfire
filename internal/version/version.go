// Package version holds the build version, set with
// -ldflags "-X github.com/YukiagoTpf/bonfire/internal/version.Version=...".
package version

import "strconv"

// Version is the release version; "dev" for local builds.
var Version = "dev"

// Build is the build number, the commit count of the source
// ("git rev-list --count HEAD"); empty for local builds. Newer builds
// replace older ones when bonfire updates itself.
var Build = ""

// BuildNumber is Build as a number; 0 when unknown.
func BuildNumber() int64 {
	n, err := strconv.ParseInt(Build, 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}
