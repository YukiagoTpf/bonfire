package hub

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/YukiagoTpf/bonfire/internal/pairing"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// HTTP limits.
const (
	maxConns    = 256
	pingEvery   = 30 * time.Second
	pingTimeout = 60 * time.Second // ~90 s without a pong ends the connection
	// Apps are pinged more often: a dead one still counts as in front, and
	// the hub then neither pushes to it nor leaves the turns it watched
	// unseen (docs/protocol.md §3.2).
	appPingEvery    = 15 * time.Second
	appPingTimeout  = 20 * time.Second
	failWindow      = 10 * time.Minute
	failsPerIP      = 10
	failsGlobal     = 100
	maxPairBody     = 4 << 10
	maxPairPlatform = 64
	sniffTimeout    = 10 * time.Second
)

// Handler serves the hub's HTTP routes (docs/protocol.md §3.4).
func (h *Hub) Handler() http.Handler {
	s := &server{hub: h, fails: newLimiter(), tickets: newTickets(), wsTickets: newWSTickets()}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/health", s.health)
	mux.HandleFunc("POST /v1/pair", s.cors("", s.pair))
	mux.HandleFunc("OPTIONS /v1/pair", s.corsPreflight(http.MethodPost, "Content-Type"))
	mux.HandleFunc("POST /v1/pair/requests", s.createPairRequest)
	mux.HandleFunc("POST /v1/pair/requests/{id}/wait", s.waitPairRequest)
	mux.HandleFunc("POST /v1/ws-ticket", s.cors("", s.wsTicket))
	mux.HandleFunc("OPTIONS /v1/ws-ticket", s.corsPreflight(http.MethodPost, "Authorization, Content-Type"))
	mux.HandleFunc("GET /v1/daemon", func(w http.ResponseWriter, r *http.Request) { s.connect(w, r, connMachine) })
	mux.HandleFunc("GET /v1/client", func(w http.ResponseWriter, r *http.Request) { s.connect(w, r, connClient) })
	mux.HandleFunc("GET /v1/hublink", func(w http.ResponseWriter, r *http.Request) { s.connect(w, r, connHubLink) })
	mux.HandleFunc("GET /v1/app/latest", s.appLatest)
	mux.HandleFunc("GET /v1/app/{platform}/{build}/package", s.appPackage)
	mux.HandleFunc("POST /v1/app/releases", s.appPublish)
	mux.HandleFunc("POST /v1/app/ios/{build}/ticket", s.appTicket)
	mux.HandleFunc("GET /v1/app/ios/{build}/manifest.plist", s.appManifest)
	mux.HandleFunc("POST /v1/uploads", s.upload)
	mux.HandleFunc("GET /v1/blobs/{id}", s.cors("ETag", s.blob))
	mux.HandleFunc("OPTIONS /v1/blobs/{id}", s.corsPreflight(http.MethodGet, "Authorization, If-None-Match, Range"))
	mux.HandleFunc("PUT /v1/personas/{family}", s.personaPut)
	mux.HandleFunc("DELETE /v1/personas/{family}", s.personaDelete)
	mux.HandleFunc("GET /v1/personas/{family}", s.cors("ETag", s.personaGet))
	mux.HandleFunc("OPTIONS /v1/personas/{family}", s.corsPreflight(http.MethodGet, "Authorization, If-None-Match"))
	mux.HandleFunc("GET /v1/install/{code}", s.installScript)
	mux.HandleFunc("GET /v1/install/{code}/bonfire/{platform}", s.installPackage)
	mux.HandleFunc("GET /v1/install/{code}/holder/{platform}", s.installHolderPackage)
	mux.HandleFunc("POST /v1/web/logout", s.webLogout)
	if h.web != nil {
		mux.HandleFunc("GET /", s.webFile)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodConnect {
			s.relay(w, r)
			return
		}
		r = extractAndScrubTicket(r)
		s.hub.log.Debug("http request", "method", r.Method, "path", scrubLogPath(r.URL.Path), "ip", s.clientIP(r))
		mux.ServeHTTP(w, r)
	})
}

// scrubLogPath returns a request path safe to log: query parameters are omitted
// so ?ticket=, ?t=, or any future query secret never enters logs, and the
// one-time code segment under /v1/install/ is replaced with REDACTED.
func scrubLogPath(rawPath string) string {
	cleaned := path.Clean("/" + rawPath)
	if rest, ok := strings.CutPrefix(cleaned, "/v1/install/"); ok && rest != "" {
		seg, tail, hasSlash := strings.Cut(rest, "/")
		redacted := "REDACTED"
		if strings.HasSuffix(seg, ".ps1") {
			redacted = "REDACTED.ps1"
		}
		if hasSlash {
			return "/v1/install/" + redacted + "/" + tail
		}
		return "/v1/install/" + redacted
	}
	return cleaned
}

type server struct {
	hub       *Hub
	fails     *limiter
	conns     atomic.Int64
	tickets   *tickets
	wsTickets *wsTickets
}

// health says only that the hub is up: no version, no id (§13.5).
func (s *server) health(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if err := s.hub.store.Ping(r.Context()); err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		w.Write([]byte(`{"ok":false}`))
		return
	}
	w.Write([]byte(`{"ok":true}`))
}

func (s *server) pair(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	origHeader := r.Header.Get("Origin")
	sameOrigin := s.webRequestOK(r, true)
	crossOrigin := !sameOrigin && origHeader != "" && s.isAllowedOrigin(origHeader)
	if origHeader != "" && !sameOrigin && !crossOrigin {
		if s.failLockedOut(w, ip) {
			return
		}
		s.fails.fail(ip)
		jsonError(w, http.StatusForbidden, "cross-origin request")
		return
	}
	var req pairing.Request
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxPairBody)).Decode(&req); err != nil || req.Code == "" {
		if s.failLockedOut(w, ip) {
			return
		}
		s.fails.fail(ip)
		jsonError(w, http.StatusBadRequest, "bad request")
		return
	}
	rawPlatform := req.Platform
	platform := clipTo(logText(strings.TrimSpace(rawPlatform)), maxPairPlatform)
	web := rawPlatform == webPlatform
	if web {
		if !sameOrigin && !crossOrigin {
			if s.failLockedOut(w, ip) {
				return
			}
			s.fails.fail(ip)
			jsonError(w, http.StatusForbidden, "cross-origin request")
			return
		}
	} else if crossOrigin {
		// Cross-origin calls from an allowlisted web origin may only pair web devices.
		if s.failLockedOut(w, ip) {
			return
		}
		s.fails.fail(ip)
		jsonError(w, http.StatusForbidden, "cross-origin pairing is for web devices only")
		return
	}
	dev, token, err := s.hub.store.RedeemPairCodeAs(strings.TrimSpace(req.Code), platform, pairAllows(rawPlatform))
	if errors.Is(err, ErrWrongRole) {
		if s.failLockedOut(w, ip) {
			return
		}
		s.fails.fail(ip)
		jsonError(w, http.StatusForbidden, "this code is not for a client; make a device code")
		return
	}
	if errors.Is(err, ErrBadCode) {
		if s.failLockedOut(w, ip) {
			return
		}
		s.fails.failGuess(ip)
		s.hub.log.Info("pairing refused", "ip", ip)
		jsonError(w, http.StatusUnauthorized, err.Error())
		return
	}
	if err != nil {
		s.hub.log.Error("pairing failed", "err", err)
		jsonError(w, http.StatusInternalServerError, "internal error")
		return
	}
	s.fails.ok(ip)
	resp := s.hub.pairResponse(dev, token)
	if web && sameOrigin {
		// Same-origin browser: the page never sees the token; scripts cannot read the cookie.
		setWebCookie(w, token, webCookieAge)
		resp.Token = ""
		s.retireOldCookie(r)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(resp)
}

func (h *Hub) pairResponse(dev *Device, token string) pairing.Response {
	role := pairing.RoleName(dev.Role)
	h.log.Info("device paired", "device", dev.ID, "name", dev.Name, "role", role, "platform", dev.Platform)
	return pairing.Response{HubID: h.ID, HubName: h.Name, DeviceID: dev.ID, Role: role, Token: token}
}

func jsonError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// failLockedOut answers 429 when this address is already over the per-IP
// or global guess limit. Callers that have a valid credential must not
// use it: they call ok and proceed.
func (s *server) failLockedOut(w http.ResponseWriter, ip string) bool {
	if !s.fails.blocked(ip) {
		return false
	}
	jsonError(w, http.StatusTooManyRequests, "too many attempts")
	return true
}

// The kinds of WebSocket connections, each for its own token role.
type connKind int

const (
	connClient connKind = iota
	connMachine
	connHubLink
)

// accepts reports whether a token role may open this kind of connection.
func (k connKind) accepts(r pb.DeviceRole) bool {
	switch k {
	case connMachine:
		return r == pb.DeviceRole_DEVICE_ROLE_MACHINE
	case connHubLink:
		return r == pb.DeviceRole_DEVICE_ROLE_HUBLINK
	}
	return canAnswer(r)
}

// connect authenticates a WebSocket and serves it as a machine, a client
// or a hub chaining this one. Rejections are close codes, so that apps
// and daemons know to stop retrying (docs/protocol.md §3.3).
func (s *server) connect(w http.ResponseWriter, r *http.Request, kind connKind) {
	ip := s.clientIP(r)
	var dev *Device
	var err error
	var opts *websocket.AcceptOptions
	cookie := ""
	presented := false
	tkParam := wsTicketFromRequest(r)
	authHeader := r.Header.Get("Authorization")
	if tkParam.present && kind == connClient {
		// Ticket auth: own origin or an allowlisted origin only, checked before
		// upgrade (docs/protocol.md §3.7).
		origHeader := r.Header.Get("Origin")
		if !s.isHubOrigin(r, origHeader) && !s.isAllowedOrigin(origHeader) {
			if s.fails.blocked(ip) {
				http.Error(w, "too many attempts", http.StatusTooManyRequests)
				return
			}
			s.fails.fail(ip)
			http.Error(w, "cross-origin request", http.StatusForbidden)
			return
		}
		orig, ok := parseExactOrigin(origHeader)
		if !ok {
			if s.fails.blocked(ip) {
				http.Error(w, "too many attempts", http.StatusTooManyRequests)
				return
			}
			s.fails.fail(ip)
			http.Error(w, "cross-origin request", http.StatusForbidden)
			return
		}
		presented = true
		opts = &websocket.AcceptOptions{InsecureSkipVerify: true}
		if !tkParam.duplicate && authHeader == "" {
			entry, status := s.wsTickets.consume(tkParam.raw, orig, s.hub.now())
			switch status {
			case wsTicketWrongOrigin:
				if s.fails.blocked(ip) {
					http.Error(w, "too many attempts", http.StatusTooManyRequests)
					return
				}
				s.fails.fail(ip)
				http.Error(w, "cross-origin request", http.StatusForbidden)
				return
			case wsTicketOK:
				dev, err = s.hub.store.DeviceByID(entry.deviceID)
				if err == nil && dev != nil && (dev.Platform != webPlatform || !canAnswer(dev.Role)) {
					dev = nil
				}
			}
		}
	} else if token, ok := strings.CutPrefix(authHeader, "Bonfire "); ok && token != "" {
		presented = true
		dev, err = s.hub.store.DeviceByToken(strings.TrimSpace(token))
	} else if token, ok := webToken(r); ok && kind == connClient {
		// A browser: the upgrade must come from this hub's page. That
		// check is stricter than websocket.Accept's (it compares the
		// scheme too) and also takes the configured url, so it replaces
		// it.
		if !s.webRequestOK(r, true) {
			if s.fails.blocked(ip) {
				http.Error(w, "too many attempts", http.StatusTooManyRequests)
				return
			}
			s.fails.fail(ip)
			http.Error(w, "cross-origin request", http.StatusForbidden)
			return
		}
		presented = true
		dev, err = s.webDevice(token)
		opts = &websocket.AcceptOptions{InsecureSkipVerify: true}
		cookie = token
	}
	var reject websocket.StatusCode
	switch {
	case errors.Is(err, ErrRevoked):
		reject = protocol.CloseRevoked
	case err != nil:
		s.hub.log.Error("token lookup failed", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	case dev == nil || !kind.accepts(dev.Role):
		reject = protocol.CloseAuth
	}
	known := err == nil && dev != nil
	if reject == 0 {
		s.fails.ok(ip)
	} else if !known && s.fails.blocked(ip) {
		http.Error(w, "too many attempts", http.StatusTooManyRequests)
		return
	}
	if cookie != "" && reject != 0 {
		setWebCookie(w, "", -1)
	}
	ws, err := websocket.Accept(w, r, opts)
	if err != nil {
		return
	}
	if reject != 0 {
		switch {
		case cookie != "" && reject == protocol.CloseAuth:
			s.fails.failOnce(ip, cookie)
		case known && reject == protocol.CloseAuth:
			s.fails.fail(ip)
		case presented && reject == protocol.CloseAuth:
			s.fails.failGuess(ip)
		case reject == protocol.CloseAuth:
			s.fails.fail(ip)
		}
		// A revoked device's token is no guess: not counted.
		ws.Close(reject, "not authorized")
		return
	}
	if s.conns.Add(1) > maxConns {
		s.conns.Add(-1)
		ws.Close(protocol.CloseTooMany, "too many connections")
		return
	}
	defer s.conns.Add(-1)

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	m := newMeter(protocol.NewWebSocket(ws), s.hub.log.With("device", dev.ID), ip)
	secure := s.secureWebSocket(r)
	name := "client"
	switch kind {
	case connMachine:
		name = "machine"
		go keepalive(ctx, ws, m, pingEvery, pingTimeout)
		err = s.hub.serveDaemon(ctx, m, dev, secure)
	case connHubLink:
		name = "hublink"
		go keepalive(ctx, ws, m, pingEvery, pingTimeout)
		err = s.hub.ServeLink(ctx, m, dev)
	default:
		go keepalive(ctx, ws, m, appPingEvery, appPingTimeout)
		err = s.hub.serveClient(ctx, m, dev, secure)
	}
	m.closed(name, err)
	ws.CloseNow()
}

// keepalive pings the peer and drops it when pongs stop.
func keepalive(ctx context.Context, ws *websocket.Conn, m *meter, every, timeout time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			pctx, cancel := context.WithTimeout(ctx, timeout)
			sent := time.Now()
			err := ws.Ping(pctx)
			cancel()
			if err != nil {
				if ctx.Err() == nil {
					m.ended("ping timeout")
					ws.Close(websocket.StatusGoingAway, "ping timeout")
				}
				return
			}
			m.pong(time.Since(sent))
		}
	}
}

// limiter counts failed pairings and logins per address in a fixed window.
// Per-IP lockout uses byIP only. global counts credential guesses (a token,
// cookie, code, or ticket that does not match) so a wide scan cannot walk
// the pairing space unnoticed; it never blocks an address that already
// authenticated in this window.
type limiter struct {
	mu     sync.Mutex
	start  time.Time
	byIP   map[string]int
	global int
	good   map[string]bool
	// Hashes of the bad secrets counted this window (failOnce).
	seen map[string]bool
}

// maxSeen bounds the secrets failOnce remembers; past it they count each
// time again.
const maxSeen = 4096

func newLimiter() *limiter {
	return &limiter{byIP: map[string]int{}, good: map[string]bool{}, seen: map[string]bool{}}
}

func (l *limiter) roll() {
	if time.Since(l.start) > failWindow {
		l.start, l.byIP, l.global, l.good, l.seen = time.Now(), map[string]int{}, 0, map[string]bool{}, map[string]bool{}
	}
}

// blocked reports whether this address is locked out for unauthenticated
// work. Requests that already presented a valid credential call ok and
// proceed; they must not consult blocked.
func (l *limiter) blocked(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.roll()
	if l.byIP[ip] >= failsPerIP {
		return true
	}
	return l.global >= failsGlobal && !l.good[ip]
}

// fail counts a request that presented no credential (empty body, no token).
// It locks this address only.
func (l *limiter) fail(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.roll()
	l.byIP[ip]++
}

// failGuess counts a presented credential that did not match. It locks this
// address and feeds the global guess guard.
func (l *limiter) failGuess(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.roll()
	l.byIP[ip]++
	l.global++
}

// failOnce counts a bad secret once per window however often it comes
// back: a browser sends a stale cookie with every image of a page, while
// a guesser tries new ones.
func (l *limiter) failOnce(ip, secret string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.roll()
	key := string(hashSecret(secret))
	if l.seen[key] {
		return
	}
	if len(l.seen) < maxSeen {
		l.seen[key] = true
	}
	l.byIP[ip]++
	l.global++
}

// ok records that ip authenticated in this window, so a later global
// guess flood does not lock it out.
func (l *limiter) ok(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.roll()
	l.good[ip] = true
}

// Serve serves handler on ln until ctx ends. With a TLS config, plain HTTP
// on the same port gets a redirect to https: people type "host:port" into
// browsers, which then try http (docs/architecture.md §14.1).
func Serve(ctx context.Context, ln net.Listener, handler http.Handler, tlsCfg *tls.Config, log *slog.Logger) error {
	errLog := slog.NewLogLogger(log.Handler(), slog.LevelDebug) // scanners cause many handshake errors
	base := func(net.Listener) context.Context { return ctx }
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second, BaseContext: base, ErrorLog: errLog}
	if tlsCfg == nil {
		go func() {
			<-ctx.Done()
			srv.Close()
		}()
		if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}

	tlsCfg = tlsCfg.Clone()
	tlsCfg.MinVersion = tls.VersionTLS12
	tlsCfg.NextProtos = []string{"http/1.1"} // WebSockets need HTTP/1.1
	secure, plain := newChanListener(ln.Addr()), newChanListener(ln.Addr())
	redirect := &http.Server{Handler: http.HandlerFunc(redirectHTTPS), ReadHeaderTimeout: 10 * time.Second, ErrorLog: errLog}
	go srv.Serve(tls.NewListener(secure, tlsCfg))
	go redirect.Serve(plain)
	go func() {
		<-ctx.Done()
		ln.Close()
		srv.Close()
		redirect.Close()
	}()
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				time.Sleep(100 * time.Millisecond)
				continue
			}
			return err
		}
		go func() {
			c.SetReadDeadline(time.Now().Add(sniffTimeout))
			br := bufio.NewReader(c)
			first, err := br.Peek(1)
			c.SetReadDeadline(time.Time{})
			if err != nil {
				c.Close()
				return
			}
			pc := &peekedConn{Conn: c, r: br}
			if first[0] == 0x16 { // TLS handshake record
				secure.put(pc)
			} else {
				plain.put(pc)
			}
		}()
	}
}

func redirectHTTPS(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "https://"+r.Host+scrubRequestURI(r.URL.RequestURI()), http.StatusMovedPermanently)
}

type peekedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *peekedConn) Read(p []byte) (int, error) { return c.r.Read(p) }

// chanListener hands out connections accepted elsewhere.
type chanListener struct {
	addr net.Addr
	ch   chan net.Conn
	done chan struct{}
	once sync.Once
}

func newChanListener(addr net.Addr) *chanListener {
	return &chanListener{addr: addr, ch: make(chan net.Conn), done: make(chan struct{})}
}

func (l *chanListener) put(c net.Conn) {
	select {
	case l.ch <- c:
	case <-l.done:
		c.Close()
	}
}

func (l *chanListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *chanListener) Close() error {
	l.once.Do(func() { close(l.done) })
	return nil
}

func (l *chanListener) Addr() net.Addr { return l.addr }
