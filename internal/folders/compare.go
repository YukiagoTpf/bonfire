package folders

import (
	"path"
	"strings"
)

// ComparisonPath cleans a directory using the environment's path syntax.
// Windows drive and UNC roots stay intact while components are cleaned.
func ComparisonPath(dir string, windows bool) string {
	if dir == "" {
		return ""
	}
	if !windows {
		return path.Clean(dir)
	}
	slash := strings.ToLower(strings.ReplaceAll(dir, "\\", "/"))
	if len(slash) >= 3 && slash[1:3] == ":/" {
		return slash[:2] + strings.TrimSuffix(path.Clean(slash[2:]), "/")
	}
	if strings.HasPrefix(slash, "//") {
		server, rest, _ := strings.Cut(slash[2:], "/")
		share, tail, _ := strings.Cut(rest, "/")
		if server == "" || share == "" {
			return ""
		}
		return "//" + server + "/" + share + strings.TrimSuffix(path.Clean("/"+tail), "/")
	}
	return path.Clean(slash)
}
