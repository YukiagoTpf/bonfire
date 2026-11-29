package hub

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"sync"
	"time"
)

// iOS installs (docs/protocol.md §3.4, docs/architecture.md §14.3): the app
// opens an itms-services link and the system fetches the manifest and the
// package itself, without the app's token. So the app first trades its
// token for a ticket that lets that one build through for a few minutes.

const ticketTTL = 10 * time.Minute

var bundleIDRe = regexp.MustCompile(`^[A-Za-z0-9.-]{1,155}$`)

type ticket struct {
	build    int64
	bundleID string
	expires  time.Time
}

// tickets are kept in memory: a restarted hub just asks for a new one.
type tickets struct {
	mu sync.Mutex
	m  map[string]ticket
}

func newTickets() *tickets { return &tickets{m: map[string]ticket{}} }

func (t *tickets) issue(build int64, bundleID string, now time.Time) (string, time.Time) {
	b := make([]byte, 16)
	rand.Read(b)
	tok := hex.EncodeToString(b)
	t.mu.Lock()
	defer t.mu.Unlock()
	for k, v := range t.m {
		if now.After(v.expires) {
			delete(t.m, k)
		}
	}
	exp := now.Add(ticketTTL)
	t.m[tok] = ticket{build: build, bundleID: bundleID, expires: exp}
	return tok, exp
}

// check finds a ticket for this build that has not run out.
func (t *tickets) check(tok string, build int64, now time.Time) (ticket, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	tk, ok := t.m[tok]
	if !ok || tk.build != build || now.After(tk.expires) {
		return ticket{}, false
	}
	return tk, true
}

// withTicket answers the request when its ticket does not let it through.
func (s *server) withTicket(w http.ResponseWriter, r *http.Request, build int64) (ticket, bool) {
	ip := s.clientIP(r)
	if s.fails.blocked(ip) {
		jsonError(w, http.StatusTooManyRequests, "too many attempts")
		return ticket{}, false
	}
	raw := r.URL.Query().Get("t")
	tk, ok := s.tickets.check(raw, build, s.hub.now())
	if !ok {
		if raw == "" {
			s.fails.fail(ip)
		} else {
			s.fails.failGuess(ip)
		}
		jsonError(w, http.StatusUnauthorized, "no valid ticket")
		return ticket{}, false
	}
	s.fails.ok(ip)
	return tk, true
}

// iosRelease finds a published iOS build.
func (s *server) iosRelease(w http.ResponseWriter, r *http.Request) (*Release, bool) {
	build, err := strconv.ParseInt(r.PathValue("build"), 10, 64)
	if err != nil || s.hub.releases == nil {
		jsonError(w, http.StatusNotFound, "no such release")
		return nil, false
	}
	rel, f, err := s.hub.releases.Package("ios", build)
	if err != nil {
		s.hub.log.Error("opening package failed", "err", err)
		jsonError(w, http.StatusInternalServerError, "internal error")
		return nil, false
	}
	if rel == nil {
		jsonError(w, http.StatusNotFound, "no such release")
		return nil, false
	}
	f.Close()
	return rel, true
}

// appTicket: POST /v1/app/ios/{build}/ticket?bundle_id=<the app's>. The
// manifest names the bundle id, which only the app knows.
func (s *server) appTicket(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(w, r) == nil {
		return
	}
	rel, ok := s.iosRelease(w, r)
	if !ok {
		return
	}
	bundleID := r.URL.Query().Get("bundle_id")
	if !bundleIDRe.MatchString(bundleID) {
		jsonError(w, http.StatusBadRequest, "bundle_id is required")
		return
	}
	tok, exp := s.tickets.issue(rel.Build, bundleID, s.hub.now())
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(map[string]any{"ticket": tok, "expires_at_ms": exp.UnixMilli()})
}

// appManifest: GET /v1/app/ios/{build}/manifest.plist?t=<ticket>, what
// itms-services reads to install the package.
func (s *server) appManifest(w http.ResponseWriter, r *http.Request) {
	rel, ok := s.iosRelease(w, r)
	if !ok {
		return
	}
	tk, ok := s.withTicket(w, r, rel.Build)
	if !ok {
		return
	}
	pkg := fmt.Sprintf("%s://%s/v1/app/ios/%d/package?t=%s", s.scheme(r), r.Host, rel.Build, url.QueryEscape(r.URL.Query().Get("t")))
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>items</key>
  <array>
    <dict>
      <key>assets</key>
      <array>
        <dict>
          <key>kind</key><string>software-package</string>
          <key>url</key><string>`)
	xml.EscapeText(&b, []byte(pkg))
	b.WriteString(`</string>
        </dict>
      </array>
      <key>metadata</key>
      <dict>
        <key>bundle-identifier</key><string>`)
	xml.EscapeText(&b, []byte(tk.bundleID))
	b.WriteString(`</string>
        <key>bundle-version</key><string>`)
	xml.EscapeText(&b, []byte(rel.Version))
	b.WriteString(`</string>
        <key>kind</key><string>software</string>
        <key>title</key><string>Bonfire</string>
      </dict>
    </dict>
  </array>
</dict>
</plist>
`)
	w.Header().Set("Content-Type", "application/xml")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(b.Bytes())
}
