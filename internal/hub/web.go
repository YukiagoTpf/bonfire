package hub

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// The web client (apps/web) in a browser. A page cannot set the
// Authorization header on a WebSocket upgrade, so a browser pairs for an
// HttpOnly cookie and sends that instead; and the hub can serve the built
// client itself, so that the page and the hub share an origin
// (docs/protocol.md §3.7, docs/architecture.md §13.2).

const (
	// webCookie holds a browser's token. __Host- makes browsers take it
	// only with Secure, Path=/ and no Domain: no other host, not even a
	// sibling subdomain, can set or shadow it.
	webCookie = "__Host-bonfire"
	// webPlatform is the pairing platform of browsers.
	webPlatform     = "web"
	desktopPlatform = "desktop"
	// Browsers cap Max-Age at 400 days.
	webCookieAge = 400 * 24 * 60 * 60
)

// webCSP is the policy of the pages the hub serves. The build puts its
// own policy in index.html (apps/web/vite.config.ts), and browsers enforce
// both: only what each allows passes. This one allows what the bundle
// needs (inline styles, agent HTML in a sandboxed frame from a blob: URL),
// connects only to this hub, cannot be framed, and runs no workers. It
// also allows blob: media, which the meta policy as of this writing does
// not (its media-src falls back to default-src 'self').
const webCSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data: blob:; font-src 'self'; media-src 'self' blob:; connect-src 'self' https: wss:; " +
	"frame-src blob:; worker-src 'none'; manifest-src 'self'; object-src 'none'; base-uri 'none'; " +
	"form-action 'none'; frame-ancestors 'none'"

func setWebCookie(w http.ResponseWriter, token string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: webCookie, Value: token, Path: "/", MaxAge: maxAge,
		Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
}

// webToken is the token of a request that has the cookie and no
// Authorization header: a header always wins.
func webToken(r *http.Request) (string, bool) {
	if r.Header.Get("Authorization") != "" {
		return "", false
	}
	c, err := r.Cookie(webCookie)
	if err != nil || c.Value == "" {
		return "", false
	}
	return c.Value, true
}

// origin is a URL's scheme, host and port, the port left out when it is
// the scheme's default.
type origin struct{ scheme, host, port string }

func parseOrigin(v string) (origin, bool) {
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return origin{}, false
	}
	port := u.Port()
	if port != "" && (port[0] < '1' || port[0] > '9') {
		return origin{}, false
	}
	if (u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80") {
		port = ""
	}
	return origin{u.Scheme, strings.ToLower(u.Hostname()), port}, true
}

// isHubOrigin reports whether an Origin header names this hub: the scheme
// the client used (https behind a proxy, which did the TLS) with the
// request's Host, or the hub's configured url. The url matters behind a
// proxy that does not pass the Host on.
func (s *server) isHubOrigin(r *http.Request, header string) bool {
	// An Origin is scheme://host[:port] and nothing else; "null" (a
	// sandboxed frame, a file) is no origin.
	o, ok := parseExactOrigin(header)
	if !ok {
		return false
	}
	if self, ok := parseOrigin(s.scheme(r) + "://" + r.Host); ok && self == o {
		return true
	}
	if a := s.hub.address(); a != nil {
		if conf, ok := parseOrigin(a.URL); ok && conf == o {
			return true
		}
	}
	return false
}

// webRequestOK applies the cookie's rules on where a request comes from.
// Requests that change things and WebSocket upgrades must carry this hub's
// Origin. Reads may come without one (an <img> sends none, and
// SameSite=Strict keeps the cookie off other sites' requests), but not
// with another site's. Sec-Fetch-Site, when the browser sends it, must be
// same-origin or none (typed or opened by the user): same-site would let a
// sibling subdomain's page embed files.
func (s *server) webRequestOK(r *http.Request, needOrigin bool) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "same-origin", "none":
	default:
		return false
	}
	o := r.Header.Get("Origin")
	if o == "" {
		return !needOrigin
	}
	return s.isHubOrigin(r, o)
}

// changes reports whether a request's method may change something.
func changes(r *http.Request) bool {
	return r.Method != http.MethodGet && r.Method != http.MethodHead
}

// webDevice looks up a cookie's token: only browsers' devices, which are
// owner or limited, authenticate with a cookie. Others are nil, as unknown
// tokens are.
func (s *server) webDevice(token string) (*Device, error) {
	dev, err := s.hub.store.DeviceByToken(token)
	if err != nil || dev == nil {
		return nil, err
	}
	if dev.Platform != webPlatform || !canAnswer(dev.Role) {
		return nil, nil
	}
	return dev, nil
}

// authenticateClient is authenticate for the endpoints the web client
// uses too (files, personas): without an Authorization header it takes the
// cookie, from this hub's pages only.
func (s *server) authenticateClient(w http.ResponseWriter, r *http.Request) *Device {
	token, ok := webToken(r)
	if !ok {
		return s.authenticate(w, r)
	}
	ip := s.clientIP(r)
	if !s.webRequestOK(r, changes(r)) {
		if s.failLockedOut(w, ip) {
			return nil
		}
		s.fails.fail(ip)
		jsonError(w, http.StatusForbidden, "cross-origin request")
		return nil
	}
	dev, err := s.webDevice(token)
	switch {
	// A stale cookie comes with every image of the page: clear it so
	// that the browser stops sending it. A revoked device's token is no
	// guess and is not counted; an unknown one counts once.
	case errors.Is(err, ErrRevoked):
		setWebCookie(w, "", -1)
		jsonError(w, http.StatusUnauthorized, "not authorized")
		return nil
	case err == nil && dev == nil:
		if s.failLockedOut(w, ip) {
			return nil
		}
		s.fails.failOnce(ip, token)
		setWebCookie(w, "", -1)
		jsonError(w, http.StatusUnauthorized, "not authorized")
		return nil
	case err != nil:
		s.hub.log.Error("token lookup failed", "err", err)
		jsonError(w, http.StatusInternalServerError, "internal error")
		return nil
	}
	s.fails.ok(ip)
	return dev
}

// webLogout revokes the browser's device and clears its cookie; its open
// connections close with 4410 at once.
func (s *server) webLogout(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	token, ok := webToken(r)
	if !ok {
		if s.failLockedOut(w, ip) {
			return
		}
		s.fails.fail(ip)
		jsonError(w, http.StatusUnauthorized, "not authorized")
		return
	}
	if !s.webRequestOK(r, true) {
		if s.failLockedOut(w, ip) {
			return
		}
		s.fails.fail(ip)
		jsonError(w, http.StatusForbidden, "cross-origin request")
		return
	}
	dev, err := s.webDevice(token)
	switch {
	case errors.Is(err, ErrRevoked):
		// Already out: only the cookie is left to clear.
		loggedOut(w)
		return
	case err != nil:
		s.hub.log.Error("token lookup failed", "err", err)
		jsonError(w, http.StatusInternalServerError, "internal error")
		return
	case dev == nil:
		if s.failLockedOut(w, ip) {
			return
		}
		s.fails.failOnce(ip, token)
		setWebCookie(w, "", -1)
		jsonError(w, http.StatusUnauthorized, "not authorized")
		return
	}
	s.fails.ok(ip)
	if err := s.hub.store.RevokeDevice(dev.ID); err != nil {
		s.hub.log.Error("revoking a device failed", "device", dev.ID, "err", err)
		jsonError(w, http.StatusInternalServerError, "internal error")
		return
	}
	s.hub.closeDevice(dev.ID)
	s.hub.log.Info("browser logged out", "device", dev.ID, "name", dev.Name)
	loggedOut(w)
}

// loggedOut clears the cookie and what the browser kept of the hub's:
// files are cached private and immutable.
func loggedOut(w http.ResponseWriter) {
	setWebCookie(w, "", -1)
	w.Header().Set("Clear-Site-Data", `"cache", "storage"`)
	w.WriteHeader(http.StatusNoContent)
}

// retireOldCookie revokes the device of the web cookie a pairing came
// with: the browser now has a new one, and the old token would be left
// with nobody holding it.
func (s *server) retireOldCookie(r *http.Request) {
	token, ok := webToken(r)
	if !ok {
		return
	}
	dev, err := s.webDevice(token)
	if err != nil || dev == nil {
		return
	}
	if err := s.hub.store.RevokeDevice(dev.ID); err != nil {
		s.hub.log.Error("revoking a browser's old device failed", "device", dev.ID, "err", err)
		return
	}
	s.hub.closeDevice(dev.ID)
	s.hub.log.Info("browser paired again; old device revoked", "device", dev.ID)
}

// closeDevice ends a device's client connections now, as a revocation
// does. A connection authenticated just before the revocation and not yet
// registered is closed by the next closeRevoked sweep.
func (h *Hub) closeDevice(id string) {
	var gone []*clientConn
	h.mu.Lock()
	for c := range h.clients {
		if c.dev.ID == id {
			gone = append(gone, c)
		}
	}
	h.mu.Unlock()
	for _, c := range gone {
		c.close(protocol.CloseRevoked, "revoked")
	}
	h.relays.closeDevice(id)
}

// pairAllows restricts browsers and the desktop app to client device codes.
func pairAllows(platform string) func(pb.DeviceRole) bool {
	if platform == webPlatform || platform == desktopPlatform {
		return canAnswer
	}
	return nil
}

// Web is the built web client (apps/web's dist) that the hub serves at
// non-/v1 paths. Files are opened through an os.Root, so neither ".." nor
// a symlink reaches outside the directory.
type Web struct {
	root *os.Root
}

// OpenWeb opens a built web client; it must have index.html.
func OpenWeb(dir string) (*Web, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	if fi, err := root.Stat("index.html"); err != nil || !fi.Mode().IsRegular() {
		root.Close()
		return nil, fmt.Errorf("web: %s has no index.html; build apps/web first", dir)
	}
	return &Web{root: root}, nil
}

// SetWeb serves a built web client at the hub's root. Call it before
// Handler.
func (h *Hub) SetWeb(w *Web) { h.web = w }

// open opens a regular file under the root.
func (wb *Web) open(name string) (*os.File, fs.FileInfo, bool) {
	f, err := wb.root.Open(name)
	if err != nil {
		return nil, nil, false
	}
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		f.Close()
		return nil, nil, false
	}
	return f, fi, true
}

// webFile serves the web client: a file by its path, or index.html for a
// path that looks like one of the client's routes (no extension), so that
// reloading a deep link works. /v1 is the API's, dotfiles are never
// served.
func (s *server) webFile(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	if p == "/v1" || strings.HasPrefix(p, "/v1/") {
		jsonError(w, http.StatusNotFound, "not found")
		return
	}
	h := w.Header()
	h.Set("Content-Security-Policy", webCSP)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	name := strings.TrimPrefix(path.Clean("/"+p), "/")
	if !webPath(name) {
		http.NotFound(w, r)
		return
	}
	if name == "" {
		name = "index.html"
	}
	f, fi, ok := s.hub.web.open(name)
	if !ok {
		if path.Ext(name) != "" {
			http.NotFound(w, r)
			return
		}
		if f, fi, ok = s.hub.web.open("index.html"); !ok {
			http.NotFound(w, r)
			return
		}
		name = "index.html"
	}
	defer f.Close()
	if strings.HasPrefix(name, "assets/") {
		// Vite names them by their content's hash.
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "no-cache")
	}
	http.ServeContent(w, r, name, fi.ModTime(), f)
}

// webPath reports whether a cleaned path may name a file of the web
// client: no part starts with a dot (dotfiles, ".."), and nothing a
// Windows path would read differently, short names like ENV~1 for .env
// included.
func webPath(name string) bool {
	if strings.ContainsAny(name, "\\:~\x00") {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if strings.HasPrefix(part, ".") {
			return false
		}
	}
	return true
}
