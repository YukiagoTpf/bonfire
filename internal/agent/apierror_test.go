package agent

import "testing"

func TestClassifyAPIError(t *testing.T) {
	for _, c := range []struct {
		text, kind string
		status     uint32
		temporary  bool
	}{
		{`API Error: 504 {"type":"https://developers.cloudflare.com/support/troubleshooting/http-status-codes/"}`, "server", 504, true},
		{"529 overloaded", "overloaded", 529, true},
		{`API Error: 429 {"error":{"type":"rate_limit_error"}}`, "rate_limit", 429, true},
		{"Claude AI usage limit reached|1762000000", "rate_limit", 0, true},
		{`API Error: 401 {"error":{"type":"authentication_error","message":"OAuth token has expired"}}`, "auth", 401, false},
		{"Invalid API key · Please run /login", "auth", 0, false},
		{`API Error: 400 {"error":{"message":"prompt is too long: 210000 tokens > 200000 maximum"}}`, "context", 400, false},
		{"Credit balance is too low", "billing", 0, false},
		{"Request timed out.", "network", 0, true},
		{"fetch failed", "network", 0, true},
		{`API Error: 400 {"error":{"message":"invalid tool"}}`, "request", 400, false},
		{"something odd", "other", 0, false},
	} {
		e := ClassifyAPIError(c.text, true)
		if e.Kind != c.kind || e.Status != c.status || e.Temporary != c.temporary || !e.GaveUp {
			t.Errorf("%q: %v", c.text, e)
		}
	}
}
