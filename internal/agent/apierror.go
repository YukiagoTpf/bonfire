package agent

import (
	"regexp"
	"strconv"
	"strings"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// statusRe finds an HTTP status in an error's words: "API Error: 529 ...",
// "529 overloaded", "status 429".
var statusRe = regexp.MustCompile(`(?i)(?:^|api error:?\s*|status(?:\s*code)?[:=\s]+|\b)([45]\d\d)\b`)

// ClassifyAPIError reads a model API error's words for what went wrong
// (docs/protocol.md §6.8). gaveUp: the agent stopped retrying.
func ClassifyAPIError(text string, gaveUp bool) *pb.ApiError {
	low := strings.ToLower(text)
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(low, w) {
				return true
			}
		}
		return false
	}
	e := &pb.ApiError{GaveUp: gaveUp}
	if m := statusRe.FindStringSubmatch(text); m != nil {
		n, _ := strconv.Atoi(m[1])
		e.Status = uint32(n)
	}
	switch s := e.Status; {
	case has("prompt is too long", "context length", "context_length", "context window", "too many tokens", "input is too long", "maximum context"):
		e.Kind = "context"
	case has("credit balance", "billing", "insufficient_quota", "insufficient balance", "payment"):
		e.Kind = "billing"
	case s == 401 || s == 403 || has("authentication", "invalid api key", "invalid x-api-key", "api key", "oauth token", "/login", "unauthorized", "permission_error", "forbidden"):
		e.Kind = "auth"
	case s == 429 || has("rate_limit", "rate limit", "usage limit", "too many requests"):
		e.Kind, e.Temporary = "rate_limit", true
	case s == 529 || has("overloaded"):
		e.Kind, e.Temporary = "overloaded", true
	case s >= 500:
		e.Kind, e.Temporary = "server", true
	case has("timeout", "timed out", "econnreset", "econnrefused", "enotfound", "socket hang up", "fetch failed", "network", "connection error", "connection refused"):
		e.Kind, e.Temporary = "network", true
	case s >= 400:
		e.Kind = "request"
	default:
		e.Kind = "other"
	}
	return e
}
