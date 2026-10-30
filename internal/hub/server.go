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
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// HTTP limits.
const (
	maxConns     = 256
	pingEvery    = 30 * time.Second
	pingTimeout  = 60 * time.Second // ~90 s without a pong ends the connection
	failWindow   = 10 * time.Minute
	failsPerIP   = 10
	failsGlobal  = 100
	maxPairBody  = 4 << 10
	sniffTimeout = 10 * time.Second
)

// Handler serves the hub's HTTP routes (docs/protocol.md §3.4).
func (h *Hub) Handler() http.Handler {
	s := &server{hub: h, fails: newLimiter()}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/health", s.health)
	mux.HandleFunc("POST /v1/pair", s.pair)
	mux.HandleFunc("GET /v1/daemon", func(w http.ResponseWriter, r *http.Request) { s.connect(w, r, true) })
	mux.HandleFunc("GET /v1/client", func(w http.ResponseWriter, r *http.Request) { s.connect(w, r, false) })
	return mux
}

type server struct {
	hub   *Hub
	fails *limiter
	conns atomic.Int64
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

// PairRequest is the body of POST /v1/pair.
type PairRequest struct {
	Code     string `json:"code"`
	Platform string `json:"platform"`
}

// PairResponse is what a redeemed pairing code returns.
type PairResponse struct {
	HubID    string `json:"hub_id"`
	HubName  string `json:"hub_name"`
	DeviceID string `json:"device_id"`
	Role     string `json:"role"`
	Token    string `json:"token"`
}

// RoleName is the JSON name of a device role.
func RoleName(r pb.DeviceRole) string {
	return strings.ToLower(strings.TrimPrefix(r.String(), "DEVICE_ROLE_"))
}

func (s *server) pair(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if s.fails.blocked(ip) {
		jsonError(w, http.StatusTooManyRequests, "too many attempts")
		return
	}
	var req PairRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxPairBody)).Decode(&req); err != nil || req.Code == "" {
		s.fails.fail(ip)
		jsonError(w, http.StatusBadRequest, "bad request")
		return
	}
	dev, token, err := s.hub.store.RedeemPairCode(strings.TrimSpace(req.Code), req.Platform)
	if errors.Is(err, ErrBadCode) {
		s.fails.fail(ip)
		s.hub.log.Info("pairing refused", "ip", ip)
		jsonError(w, http.StatusUnauthorized, err.Error())
		return
	}
	if err != nil {
		s.hub.log.Error("pairing failed", "err", err)
		jsonError(w, http.StatusInternalServerError, "internal error")
		return
	}
	s.hub.log.Info("device paired", "device", dev.ID, "name", dev.Name, "role", RoleName(dev.Role), "platform", req.Platform)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(PairResponse{
		HubID: s.hub.ID, HubName: s.hub.Name, DeviceID: dev.ID, Role: RoleName(dev.Role), Token: token,
	})
}

func jsonError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// connect authenticates a WebSocket and serves it as a machine or client.
// Rejections are close codes, so that apps and daemons know to stop
// retrying (docs/protocol.md §3.3).
func (s *server) connect(w http.ResponseWriter, r *http.Request, machine bool) {
	ip := clientIP(r)
	if s.fails.blocked(ip) {
		http.Error(w, "too many attempts", http.StatusTooManyRequests)
		return
	}
	var dev *Device
	var err error
	if token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bonfire "); ok && token != "" {
		dev, err = s.hub.store.DeviceByToken(strings.TrimSpace(token))
	}
	var reject websocket.StatusCode
	switch {
	case errors.Is(err, ErrRevoked):
		reject = protocol.CloseRevoked
	case err != nil:
		s.hub.log.Error("token lookup failed", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	case dev == nil || machine != (dev.Role == pb.DeviceRole_DEVICE_ROLE_MACHINE):
		reject = protocol.CloseAuth
	}
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	if reject != 0 {
		s.fails.fail(ip)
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
	go keepalive(ctx, ws)
	t := protocol.NewWebSocket(ws)
	if machine {
		err = s.hub.ServeDaemon(ctx, t, dev)
	} else {
		err = s.hub.ServeClient(ctx, t, dev)
	}
	s.hub.log.Debug("connection ended", "device", dev.ID, "err", err)
	ws.CloseNow()
}

// keepalive pings the peer and drops it when pongs stop.
func keepalive(ctx context.Context, ws *websocket.Conn) {
	t := time.NewTicker(pingEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			pctx, cancel := context.WithTimeout(ctx, pingTimeout)
			err := ws.Ping(pctx)
			cancel()
			if err != nil {
				if ctx.Err() == nil {
					ws.Close(websocket.StatusGoingAway, "ping timeout")
				}
				return
			}
		}
	}
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// limiter counts failed pairings and logins per address in a fixed window.
type limiter struct {
	mu     sync.Mutex
	start  time.Time
	byIP   map[string]int
	global int
}

func newLimiter() *limiter { return &limiter{byIP: map[string]int{}} }

func (l *limiter) roll() {
	if time.Since(l.start) > failWindow {
		l.start, l.byIP, l.global = time.Now(), map[string]int{}, 0
	}
}

func (l *limiter) blocked(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.roll()
	return l.byIP[ip] >= failsPerIP || l.global >= failsGlobal
}

func (l *limiter) fail(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.roll()
	l.byIP[ip]++
	l.global++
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
	http.Redirect(w, r, "https://"+r.Host+r.URL.RequestURI(), http.StatusMovedPermanently)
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
