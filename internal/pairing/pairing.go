// Package pairing is the client side of kindle: trading a one-time code
// for a token (docs/architecture.md §13.3, docs/protocol.md §3.4).
package pairing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/certpin"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Request is the body of POST /v1/pair.
type Request struct {
	Code     string `json:"code"`
	Platform string `json:"platform"`
}

// Response is what a redeemed code returns.
type Response struct {
	HubID    string `json:"hub_id"`
	HubName  string `json:"hub_name"`
	DeviceID string `json:"device_id"`
	Role     string `json:"role"`
	Token    string `json:"token,omitempty"` // not for browsers: they get a cookie
}

// RoleName is the JSON name of a device role.
func RoleName(r pb.DeviceRole) string {
	return strings.ToLower(strings.TrimPrefix(r.String(), "DEVICE_ROLE_"))
}

// NormalizeURL checks a hub address and drops a trailing slash.
func NormalizeURL(hub string) (string, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(hub), "/"))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "", fmt.Errorf("%q is not a hub address like https://hub.example.com:8443", hub)
	}
	return u.String(), nil
}

// Redeem trades a pairing code for a token. pin is the hub's certificate
// pin when it is self-signed.
func Redeem(ctx context.Context, hubURL, code, platform, pin string) (*Response, error) {
	body, _ := json.Marshal(Request{Code: strings.TrimSpace(code), Platform: platform})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hubURL+"/v1/pair", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := certpin.Client(pin).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return nil, errors.New("the code is wrong, expired or already used; make a new one")
	case http.StatusTooManyRequests:
		return nil, errors.New("too many failed attempts; wait 10 minutes")
	default:
		return nil, fmt.Errorf("hub said %s: %s", resp.Status, strings.TrimSpace(string(b)))
	}
	var out Response
	if err := json.Unmarshal(b, &out); err != nil || out.Token == "" {
		return nil, fmt.Errorf("unexpected reply from the hub")
	}
	return &out, nil
}
