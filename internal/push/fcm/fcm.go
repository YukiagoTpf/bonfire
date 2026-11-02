// Package fcm sends Firebase Cloud Messaging data messages through the
// HTTP v1 API with a service account (docs/architecture.md §9.2).
package fcm

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	scope    = "https://www.googleapis.com/auth/firebase.messaging"
	endpoint = "https://fcm.googleapis.com"
)

// ErrBadToken means the device's token is no longer valid; forget it.
var ErrBadToken = errors.New("fcm: token is not registered")

// Sender sends messages for one Firebase project.
type Sender struct {
	ProjectID string
	email     string
	keyID     string
	key       *rsa.PrivateKey
	tokenURI  string
	// For tests: the API's base URL and the HTTP client.
	Endpoint string
	Client   *http.Client

	mu     sync.Mutex
	access string
	expiry time.Time
}

// Load reads a service account key file (JSON, from the Firebase console).
func Load(path string) (*Sender, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(b)
}

// Parse reads a service account key.
func Parse(b []byte) (*Sender, error) {
	var sa struct {
		Type         string `json:"type"`
		ProjectID    string `json:"project_id"`
		PrivateKeyID string `json:"private_key_id"`
		PrivateKey   string `json:"private_key"`
		ClientEmail  string `json:"client_email"`
		TokenURI     string `json:"token_uri"`
	}
	if err := json.Unmarshal(b, &sa); err != nil {
		return nil, fmt.Errorf("fcm: service account: %w", err)
	}
	if sa.Type != "service_account" || sa.ProjectID == "" || sa.ClientEmail == "" || sa.PrivateKey == "" {
		return nil, errors.New("fcm: not a service account key")
	}
	block, _ := pem.Decode([]byte(sa.PrivateKey))
	if block == nil {
		return nil, errors.New("fcm: service account: bad private key")
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("fcm: service account: %w", err)
	}
	key, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("fcm: service account: not an RSA key")
	}
	if sa.TokenURI == "" {
		sa.TokenURI = "https://oauth2.googleapis.com/token"
	}
	return &Sender{ProjectID: sa.ProjectID, email: sa.ClientEmail, keyID: sa.PrivateKeyID, key: key, tokenURI: sa.TokenURI}, nil
}

func (s *Sender) client() *http.Client {
	if s.Client != nil {
		return s.Client
	}
	return http.DefaultClient
}

// Message is one data message. Data values must be strings.
type Message struct {
	Token string
	Data  map[string]string
	// A newer message with the same key replaces an undelivered older one.
	CollapseKey string
	TTL         time.Duration
	// Normal priority: delivered when the phone is awake, held while it
	// dozes. Otherwise high priority, which wakes it.
	Normal bool
}

// Send delivers a data message, high-priority unless m.Normal.
func (s *Sender) Send(ctx context.Context, m Message) error {
	err := s.send(ctx, m)
	var ae *authError
	if errors.As(err, &ae) {
		// The access token went stale early; get a new one once.
		s.mu.Lock()
		s.access = ""
		s.mu.Unlock()
		err = s.send(ctx, m)
	}
	return err
}

type authError struct{ msg string }

func (e *authError) Error() string { return e.msg }

func (s *Sender) send(ctx context.Context, m Message) error {
	tok, err := s.token(ctx)
	if err != nil {
		return err
	}
	android := map[string]any{"priority": "high"}
	if m.Normal {
		android["priority"] = "normal"
	}
	if m.CollapseKey != "" {
		android["collapse_key"] = m.CollapseKey
	}
	if m.TTL > 0 {
		android["ttl"] = fmt.Sprintf("%ds", int(m.TTL.Seconds()))
	}
	body, err := json.Marshal(map[string]any{"message": map[string]any{"token": m.Token, "data": m.Data, "android": android}})
	if err != nil {
		return err
	}
	base := s.Endpoint
	if base == "" {
		base = endpoint
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/projects/"+url.PathEscape(s.ProjectID)+"/messages:send", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client().Do(req)
	if err != nil {
		return fmt.Errorf("fcm: %w", err)
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode == http.StatusOK {
		return nil
	}
	return sendError(resp.StatusCode, rb)
}

// sendError classifies an error reply.
func sendError(status int, body []byte) error {
	var e struct {
		Error struct {
			Message string `json:"message"`
			Status  string `json:"status"`
			Details []struct {
				ErrorCode string `json:"errorCode"`
			} `json:"details"`
		} `json:"error"`
	}
	json.Unmarshal(body, &e)
	code := ""
	for _, d := range e.Error.Details {
		if d.ErrorCode != "" {
			code = d.ErrorCode
		}
	}
	msg := fmt.Sprintf("fcm: %d %s %s: %s", status, e.Error.Status, code, e.Error.Message)
	switch {
	case status == http.StatusUnauthorized:
		return &authError{msg}
	case code == "UNREGISTERED" || code == "SENDER_ID_MISMATCH":
		return fmt.Errorf("%w (%s)", ErrBadToken, msg)
	case code == "INVALID_ARGUMENT" && strings.Contains(e.Error.Message, "registration token"):
		return fmt.Errorf("%w (%s)", ErrBadToken, msg)
	}
	return errors.New(msg)
}

// token returns an OAuth access token, refreshing it before it expires.
func (s *Sender) token(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if s.access != "" && now.Before(s.expiry.Add(-time.Minute)) {
		return s.access, nil
	}
	assertion, err := s.assertion(now)
	if err != nil {
		return "", err
	}
	form := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {assertion}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.tokenURI, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := s.client().Do(req)
	if err != nil {
		return "", fmt.Errorf("fcm: access token: %w", err)
	}
	defer resp.Body.Close()
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&out)
	if resp.StatusCode != http.StatusOK || out.AccessToken == "" {
		return "", fmt.Errorf("fcm: access token: %d %s %s", resp.StatusCode, out.Error, out.Description)
	}
	s.access, s.expiry = out.AccessToken, now.Add(time.Duration(out.ExpiresIn)*time.Second)
	return s.access, nil
}

// assertion is the signed JWT exchanged for an access token.
func (s *Sender) assertion(now time.Time) (string, error) {
	enc := base64.RawURLEncoding
	header, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT", "kid": s.keyID})
	claims, _ := json.Marshal(map[string]any{
		"iss": s.email, "scope": scope, "aud": s.tokenURI,
		"iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
	})
	signing := enc.EncodeToString(header) + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, s.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return signing + "." + enc.EncodeToString(sig), nil
}
