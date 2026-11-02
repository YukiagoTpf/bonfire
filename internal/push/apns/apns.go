// Package apns sends notifications through Apple's push service with a
// token-based key (.p8) over HTTP/2 (docs/architecture.md §9.2).
package apns

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"
)

// The two services: development builds get tokens from the sandbox.
const (
	ProductionURL = "https://api.push.apple.com"
	SandboxURL    = "https://api.sandbox.push.apple.com"
)

// Apple takes a provider token for an hour and wants a new one no more
// often than every 20 minutes.
const tokenAge = 40 * time.Minute

// ErrBadToken means the device token is not valid (any more) for the app;
// forget it.
var ErrBadToken = errors.New("apns: device token is not valid")

// Sender sends notifications for one team's key.
type Sender struct {
	KeyID  string
	TeamID string
	key    *ecdsa.PrivateKey
	// For tests: the services' base URLs and the HTTP client, which must
	// speak HTTP/2.
	Production string
	Sandbox    string
	Client     *http.Client

	mu     sync.Mutex
	jwt    string
	issued time.Time
}

// Load reads a key file (AuthKey_<key id>.p8, from the developer account).
func Load(path, keyID, teamID string) (*Sender, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(b, keyID, teamID)
}

// Parse reads a key in PEM (PKCS #8, P-256).
func Parse(b []byte, keyID, teamID string) (*Sender, error) {
	if keyID == "" || teamID == "" {
		return nil, errors.New("apns: key id and team id are required")
	}
	block, _ := pem.Decode(b)
	if block == nil {
		return nil, errors.New("apns: key is not PEM")
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("apns: key: %w", err)
	}
	ec, ok := k.(*ecdsa.PrivateKey)
	if !ok || ec.Curve != elliptic.P256() {
		return nil, errors.New("apns: key is not a P-256 key")
	}
	return &Sender{
		KeyID: keyID, TeamID: teamID, key: ec,
		Production: ProductionURL, Sandbox: SandboxURL,
		Client: &http.Client{Timeout: 30 * time.Second},
	}, nil
}

// Notification is one push to one device.
type Notification struct {
	Token string
	// The app's bundle id.
	Topic   string
	Sandbox bool
	// "alert", "background" or "liveactivity".
	PushType string
	// 10: now; 5: when it suits the phone (required for background).
	Priority   int
	CollapseID string
	// Until when the service keeps it for a phone that is off; zero: it
	// tries once and does not keep it.
	Expiration time.Time
	// The JSON payload, with "aps".
	Payload []byte
}

// Send delivers a notification.
func (s *Sender) Send(ctx context.Context, n Notification) error {
	base := s.Production
	if n.Sandbox {
		base = s.Sandbox
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/3/device/"+n.Token, bytes.NewReader(n.Payload))
	if err != nil {
		return err
	}
	jwt, err := s.providerToken()
	if err != nil {
		return err
	}
	req.Header.Set("authorization", "bearer "+jwt)
	req.Header.Set("apns-topic", n.Topic)
	req.Header.Set("apns-push-type", n.PushType)
	req.Header.Set("apns-priority", strconv.Itoa(n.Priority))
	if n.CollapseID != "" {
		req.Header.Set("apns-collapse-id", n.CollapseID)
	}
	exp := int64(0)
	if !n.Expiration.IsZero() {
		exp = n.Expiration.Unix()
	}
	req.Header.Set("apns-expiration", strconv.FormatInt(exp, 10))
	req.Header.Set("content-type", "application/json")
	resp, err := s.Client.Do(req)
	if err != nil {
		return fmt.Errorf("apns: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	var e struct {
		Reason string `json:"reason"`
	}
	json.Unmarshal(body, &e)
	switch e.Reason {
	case "BadDeviceToken", "Unregistered", "DeviceTokenNotForTopic":
		return fmt.Errorf("%w: %s", ErrBadToken, e.Reason)
	case "ExpiredProviderToken", "InvalidProviderToken":
		s.mu.Lock()
		s.jwt = ""
		s.mu.Unlock()
	}
	return fmt.Errorf("apns: %s %s", resp.Status, e.Reason)
}

// providerToken is the signed JWT the service authenticates the team by.
func (s *Sender) providerToken() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.jwt != "" && time.Since(s.issued) < tokenAge {
		return s.jwt, nil
	}
	now := time.Now()
	enc := base64.RawURLEncoding
	header, _ := json.Marshal(map[string]string{"alg": "ES256", "kid": s.KeyID})
	claims, _ := json.Marshal(map[string]any{"iss": s.TeamID, "iat": now.Unix()})
	signing := enc.EncodeToString(header) + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signing))
	r, ss, err := ecdsa.Sign(rand.Reader, s.key, sum[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	ss.FillBytes(sig[32:])
	s.jwt, s.issued = signing+"."+enc.EncodeToString(sig), now
	return s.jwt, nil
}
