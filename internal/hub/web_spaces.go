package hub

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Cross-origin web spaces (docs/spaces.md §2.3, docs/protocol.md §3.7):
// an operator may list exact origins of other Firelink web UIs in
// [web] allowed_origins. Those origins get CORS on pairing, ticket minting,
// and blob/avatar GETs, and may open /v1/client using a single-use 30 s
// ticket instead of cookies (the device token never enters a URL).

const (
	wsTicketTTL          = 30 * time.Second
	wsTicketMaxPerDevice = 16
	wsTicketMaxTotal     = 1024
	maxAllowedOrigins    = 64
	corsMaxAge           = "600"
)

// parseExactOrigin parses a strict origin: scheme://host[:port] with no
// wildcards, whitespace, credentials, path, query, fragment, or invalid port.
func parseExactOrigin(v string) (origin, bool) {
	if v == "" || v != strings.TrimSpace(v) || strings.ContainsAny(v, "*?#\r\n\t ") {
		return origin{}, false
	}
	u, err := url.Parse(v)
	if err != nil || u.Opaque != "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return origin{}, false
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return origin{}, false
	}
	if strings.HasSuffix(u.Host, ":") {
		return origin{}, false
	}
	port := u.Port()
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return origin{}, false
		}
	}
	if (u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80") {
		port = ""
	}
	return origin{scheme: u.Scheme, host: strings.ToLower(u.Hostname()), port: port}, true
}

// parseAllowedOrigin parses an entry for [web] allowed_origins: exact
// https://host[:port] origins only, except http://localhost[:port] and
// http://127.0.0.1[:port] for local development.
func parseAllowedOrigin(v string) (origin, bool) {
	o, ok := parseExactOrigin(v)
	if !ok {
		return origin{}, false
	}
	if o.scheme == "https" {
		return o, true
	}
	if o.scheme == "http" && (o.host == "localhost" || o.host == "127.0.0.1") {
		return o, true
	}
	return origin{}, false
}

// ValidateAllowedOrigins checks every entry of [web] allowed_origins:
// exact https origins (plus http://localhost and http://127.0.0.1 on any port
// for development), no wildcards or paths.
func ValidateAllowedOrigins(origins []string) error {
	if len(origins) > maxAllowedOrigins {
		return fmt.Errorf("at most %d allowed_origins", maxAllowedOrigins)
	}
	for _, raw := range origins {
		if _, ok := parseAllowedOrigin(raw); !ok {
			return fmt.Errorf("invalid origin %q (expected exact https://host[:port], or http://localhost[:port] / http://127.0.0.1[:port] for development)", raw)
		}
	}
	return nil
}

// SetAllowedOrigins sets the exact web origins that may access this hub
// cross-origin (CORS on the web endpoints and ticket-authenticated /v1/client).
// Empty leaves cross-origin access off. Call before Handler.
func (h *Hub) SetAllowedOrigins(origins []string) error {
	if err := ValidateAllowedOrigins(origins); err != nil {
		return err
	}
	if len(origins) == 0 {
		h.allowedOrigins = nil
		return nil
	}
	m := make(map[origin]bool, len(origins))
	for _, raw := range origins {
		o, _ := parseAllowedOrigin(raw)
		m[o] = true
	}
	h.allowedOrigins = m
	return nil
}

func (s *server) isAllowedOrigin(header string) bool {
	if len(s.hub.allowedOrigins) == 0 || header == "" {
		return false
	}
	o, ok := parseAllowedOrigin(header)
	return ok && s.hub.allowedOrigins[o]
}

// cors wraps a handler on the endpoints the web client needs from another
// space. It adds Access-Control-Allow-Origin only for allowlisted origins
// (never wildcards, never Access-Control-Allow-Credentials).
func (s *server) cors(exposeHeaders string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if len(s.hub.allowedOrigins) > 0 {
			w.Header().Add("Vary", "Origin")
			if orig := r.Header.Get("Origin"); orig != "" && !s.isHubOrigin(r, orig) && s.isAllowedOrigin(orig) {
				w.Header().Set("Access-Control-Allow-Origin", orig)
				if exposeHeaders != "" {
					w.Header().Set("Access-Control-Expose-Headers", exposeHeaders)
				}
			}
		}
		next(w, r)
	}
}

// corsPreflight handles OPTIONS for a CORS-enabled endpoint. When
// allowed_origins is empty it responds 405 to preserve default behaviour.
func (s *server) corsPreflight(allowedMethod, allowedHeaders string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if len(s.hub.allowedOrigins) == 0 {
			w.Header().Set("Allow", allowedMethod)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		h := w.Header()
		h.Add("Vary", "Origin")
		h.Add("Vary", "Access-Control-Request-Method")
		h.Add("Vary", "Access-Control-Request-Headers")
		orig := r.Header.Get("Origin")
		if !s.isAllowedOrigin(orig) {
			jsonError(w, http.StatusForbidden, "origin not allowed")
			return
		}
		reqMethod := strings.TrimSpace(r.Header.Get("Access-Control-Request-Method"))
		if reqMethod != "" && reqMethod != allowedMethod {
			jsonError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		h.Set("Access-Control-Allow-Origin", orig)
		h.Set("Access-Control-Allow-Methods", allowedMethod)
		h.Set("Access-Control-Allow-Headers", allowedHeaders)
		h.Set("Access-Control-Max-Age", corsMaxAge)
		w.WriteHeader(http.StatusNoContent)
	}
}

// --- single-use WebSocket tickets (POST /v1/ws-ticket)

type wsTicketEntry struct {
	deviceID  string
	origin    origin
	hasOrigin bool
	seq       uint64
	expires   time.Time
}

type wsTickets struct {
	mu  sync.Mutex
	seq uint64
	m   map[[32]byte]wsTicketEntry
}

func newWSTickets() *wsTickets {
	return &wsTickets{m: map[[32]byte]wsTicketEntry{}}
}

func (t *wsTickets) issue(deviceID string, orig origin, hasOrigin bool, now time.Time) (string, time.Time, bool) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", time.Time{}, false
	}
	raw := base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(raw))

	t.mu.Lock()
	defer t.mu.Unlock()
	// Evict expired entries first; map size is capped at wsTicketMaxTotal.
	var devCount int
	var oldestKey [32]byte
	var oldestSeq uint64
	hasOldest := false
	for k, v := range t.m {
		if !now.Before(v.expires) {
			delete(t.m, k)
			continue
		}
		if v.deviceID == deviceID {
			devCount++
			if !hasOldest || v.seq < oldestSeq {
				oldestKey, oldestSeq, hasOldest = k, v.seq, true
			}
		}
	}
	if devCount >= wsTicketMaxPerDevice && hasOldest {
		delete(t.m, oldestKey)
	}
	if len(t.m) >= wsTicketMaxTotal {
		return "", time.Time{}, false
	}
	t.seq++
	exp := now.Add(wsTicketTTL)
	t.m[sum] = wsTicketEntry{
		deviceID:  deviceID,
		origin:    orig,
		hasOrigin: hasOrigin,
		seq:       t.seq,
		expires:   exp,
	}
	return raw, exp, true
}

type wsTicketStatus int

const (
	wsTicketBad wsTicketStatus = iota
	wsTicketWrongOrigin
	wsTicketOK
)

// consume checks and removes a ticket atomically. When the ticket is bound to
// a minting origin that does not match orig, it returns wsTicketWrongOrigin
// without burning the ticket (so another origin cannot DoS an active ticket).
func (t *wsTickets) consume(raw string, orig origin, now time.Time) (wsTicketEntry, wsTicketStatus) {
	if raw == "" || len(raw) > 128 {
		return wsTicketEntry{}, wsTicketBad
	}
	sum := sha256.Sum256([]byte(raw))
	t.mu.Lock()
	defer t.mu.Unlock()
	entry, ok := t.m[sum]
	if !ok {
		return wsTicketEntry{}, wsTicketBad
	}
	if !now.Before(entry.expires) {
		delete(t.m, sum)
		return wsTicketEntry{}, wsTicketBad
	}
	if entry.hasOrigin && entry.origin != orig {
		return wsTicketEntry{}, wsTicketWrongOrigin
	}
	delete(t.m, sum)
	return entry, wsTicketOK
}

// wsTicket: POST /v1/ws-ticket. Requires Authorization: Bonfire <token> for an
// owner or limited web device and returns a random single-use ticket valid for
// 30 s, bound to that device (and minting Origin when present).
func (s *server) wsTicket(w http.ResponseWriter, r *http.Request) {
	dev := s.authenticate(w, r)
	if dev == nil {
		return
	}
	if dev.Platform != webPlatform || !canAnswer(dev.Role) {
		jsonError(w, http.StatusForbidden, "only web client devices may request a socket ticket")
		return
	}
	var orig origin
	var hasOrigin bool
	if origHeader := r.Header.Get("Origin"); origHeader != "" {
		if !s.isHubOrigin(r, origHeader) && !s.isAllowedOrigin(origHeader) {
			s.fails.fail(s.clientIP(r))
			jsonError(w, http.StatusForbidden, "cross-origin request")
			return
		}
		var ok bool
		orig, ok = parseExactOrigin(origHeader)
		if !ok {
			s.fails.fail(s.clientIP(r))
			jsonError(w, http.StatusForbidden, "cross-origin request")
			return
		}
		hasOrigin = true
	}
	tok, exp, ok := s.wsTickets.issue(dev.ID, orig, hasOrigin, s.hub.now())
	if !ok {
		jsonError(w, http.StatusServiceUnavailable, "too many pending tickets")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(map[string]any{
		"ticket":        tok,
		"expires_at_ms": exp.UnixMilli(),
	})
}

// --- ticket scrubbing from URLs and access logs

type wsTicketCtxKey struct{}

type wsTicketParam struct {
	raw       string
	present   bool
	duplicate bool
}

// extractAndScrubTicket reads any ?ticket= query parameter, replaces every
// ticket value in r.URL.RawQuery and r.RequestURI with REDACTED, and stores the
// raw value in the request context so no downstream handler or access logger
// can log the ticket.
func extractAndScrubTicket(r *http.Request) *http.Request {
	if r == nil || r.URL == nil {
		return r
	}
	rawQuery := r.URL.RawQuery
	if !rawQueryHasTicket(rawQuery) && !rawQueryHasTicket(queryPart(r.RequestURI)) {
		return r
	}
	var p wsTicketParam
	if rawQuery != "" {
		vals, err := url.ParseQuery(rawQuery)
		if err != nil {
			// Malformed query containing ticket: fail closed and still scrub.
			p.present = true
			p.duplicate = true
		} else if list, ok := vals["ticket"]; ok {
			p.present = true
			if len(list) == 1 {
				p.raw = list[0]
			} else {
				p.duplicate = true
			}
		}
		r.URL.RawQuery = scrubRawQuery(rawQuery)
	}
	if r.RequestURI != "" {
		r.RequestURI = scrubRequestURI(r.RequestURI)
	}
	if !p.present {
		return r
	}
	return r.WithContext(context.WithValue(r.Context(), wsTicketCtxKey{}, p))
}

func wsTicketFromRequest(r *http.Request) wsTicketParam {
	p, _ := r.Context().Value(wsTicketCtxKey{}).(wsTicketParam)
	return p
}

func queryPart(rawURI string) string {
	_, q, ok := strings.Cut(rawURI, "?")
	if !ok {
		return ""
	}
	return q
}

func rawQueryHasTicket(q string) bool {
	if q == "" {
		return false
	}
	return strings.Contains(strings.ToLower(q), "ticket")
}

// scrubRawQuery replaces the value of every ticket parameter in a query string
// with REDACTED, preserving non-secret parameters.
func scrubRawQuery(rawQuery string) string {
	if rawQuery == "" || !rawQueryHasTicket(rawQuery) {
		return rawQuery
	}
	parts := strings.Split(rawQuery, "&")
	changed := false
	for i, part := range parts {
		// Also guard against legacy semicolon separators.
		if strings.Contains(part, ";") {
			subs := strings.Split(part, ";")
			subChanged := false
			for j, sub := range subs {
				if k, _, hasEq := strings.Cut(sub, "="); strings.EqualFold(k, "ticket") {
					if hasEq {
						subs[j] = k + "=REDACTED"
					}
					subChanged = true
				}
			}
			if subChanged {
				parts[i] = strings.Join(subs, ";")
				changed = true
			}
			continue
		}
		k, _, hasEq := strings.Cut(part, "=")
		if strings.EqualFold(k, "ticket") {
			if hasEq {
				parts[i] = k + "=REDACTED"
			}
			changed = true
		}
	}
	if !changed {
		return rawQuery
	}
	return strings.Join(parts, "&")
}

func scrubRequestURI(uri string) string {
	p, q, ok := strings.Cut(uri, "?")
	if !ok {
		return uri
	}
	return p + "?" + scrubRawQuery(q)
}
