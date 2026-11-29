package hub

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// CONNECT relay defaults (docs/spaces.md). Hub fields override when set.
const (
	defaultRelayMaxPerDevice = 4
	defaultRelayMaxPerSpace  = 8
	defaultRelayBytesPerSec  = 2 << 20
	defaultRelayIdle         = 60 * time.Second
)

func (h *Hub) relaySettings() (perDev, perSpace, bps int, idle time.Duration) {
	perDev, perSpace, bps, idle = defaultRelayMaxPerDevice, defaultRelayMaxPerSpace, defaultRelayBytesPerSec, defaultRelayIdle
	if h.relayMaxPerDevice > 0 {
		perDev = h.relayMaxPerDevice
	}
	if h.relayMaxPerSpace > 0 {
		perSpace = h.relayMaxPerSpace
	}
	if h.relayBytesPerSec > 0 {
		bps = h.relayBytesPerSec
	}
	if h.relayIdle > 0 {
		idle = h.relayIdle
	}
	return
}

var (
	errRelayUnknown = errors.New("space not configured")
	errRelayDown    = errors.New("space unreachable")
)

// relayGate counts concurrent CONNECT tunnels per device and per space.
type relayGate struct {
	mu     sync.Mutex
	device map[string]int
	space  map[string]int
}

func (g *relayGate) acquire(device, space string, maxDev, maxSpace int) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.device == nil {
		g.device, g.space = map[string]int{}, map[string]int{}
	}
	if g.device[device] >= maxDev || g.space[space] >= maxSpace {
		return false
	}
	g.device[device]++
	g.space[space]++
	return true
}

func (g *relayGate) release(device, space string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.device[device] > 0 {
		g.device[device]--
		if g.device[device] == 0 {
			delete(g.device, device)
		}
	}
	if g.space[space] > 0 {
		g.space[space]--
		if g.space[space] == 0 {
			delete(g.space, space)
		}
	}
}

func relayError(w http.ResponseWriter, status int, msg string) {
	if status == http.StatusProxyAuthRequired {
		w.Header().Set("Proxy-Authenticate", "Bonfire")
	}
	http.Error(w, msg, status)
}

func relayToken(r *http.Request) string {
	h := r.Header.Get("Proxy-Authorization")
	if t, ok := strings.CutPrefix(h, "Bonfire "); ok {
		return strings.TrimSpace(t)
	}
	return ""
}

func relayHubID(r *http.Request) string {
	host := r.Host
	if host == "" {
		host = r.URL.Host
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		return h
	}
	return host
}

// relayTCPAddr is host:port of a hub URL for a raw TCP dial (the inner TLS
// is the client's).
func relayTCPAddr(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", errRelayDown
	}
	host := u.Host
	if _, _, err := net.SplitHostPort(host); err != nil {
		port := "443"
		if u.Scheme == "http" || u.Scheme == "ws" {
			port = "80"
		}
		host = net.JoinHostPort(u.Hostname(), port)
	}
	return host, nil
}

func (h *Hub) lookupRelay(hubID string) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	found := false
	for _, u := range h.uplinks {
		if !u.cfg.Relay || u.remoteID != hubID {
			continue
		}
		found = true
		if u.welcomed && u.relayAddr != "" {
			return u.relayAddr, nil
		}
	}
	if found {
		return "", errRelayDown
	}
	return "", errRelayUnknown
}

func (h *Hub) dialRelay(ctx context.Context, addr string) (net.Conn, error) {
	if h.relayDial != nil {
		return h.relayDial(ctx, "tcp", addr)
	}
	var d net.Dialer
	return d.DialContext(ctx, "tcp", addr)
}

// relay is HTTP CONNECT on the hub's TLS listener: a standard HTTPS proxy
// so URLSession / OkHttp / Electron can use this hub as a proxy. The
// target host is a space hub_id (not DNS); port 443 is conventional.
func (s *server) relay(w http.ResponseWriter, r *http.Request) {
	h := s.hub
	token := relayToken(r)
	if token == "" {
		relayError(w, http.StatusProxyAuthRequired, "proxy authentication required")
		return
	}
	dev, err := h.store.DeviceByToken(token)
	switch {
	case errors.Is(err, ErrRevoked):
		relayError(w, http.StatusForbidden, "device revoked")
		return
	case err != nil:
		h.log.Error("relay token lookup failed", "err", err)
		relayError(w, http.StatusInternalServerError, "internal error")
		return
	case dev == nil:
		relayError(w, http.StatusProxyAuthRequired, "proxy authentication required")
		return
	case dev.Role != pb.DeviceRole_DEVICE_ROLE_OWNER && dev.Role != pb.DeviceRole_DEVICE_ROLE_LIMITED:
		relayError(w, http.StatusForbidden, "this device may not relay")
		return
	}
	hubID := relayHubID(r)
	if !validID(hubID) {
		relayError(w, http.StatusBadRequest, "bad target")
		return
	}
	addr, err := h.lookupRelay(hubID)
	switch {
	case errors.Is(err, errRelayUnknown):
		relayError(w, http.StatusNotFound, "space not configured")
		return
	case err != nil:
		relayError(w, http.StatusBadGateway, "space unreachable")
		return
	}
	perDev, perSpace, bps, idle := h.relaySettings()
	if !h.relays.acquire(dev.ID, hubID, perDev, perSpace) {
		relayError(w, http.StatusTooManyRequests, "too many relays")
		return
	}
	defer h.relays.release(dev.ID, hubID)

	dctx, cancel := context.WithTimeout(r.Context(), callTimeout)
	remote, err := h.dialRelay(dctx, addr)
	cancel()
	if err != nil {
		relayError(w, http.StatusBadGateway, "space unreachable")
		return
	}
	defer remote.Close()

	hj, ok := w.(http.Hijacker)
	if !ok {
		relayError(w, http.StatusInternalServerError, "relay unsupported")
		return
	}
	client, buf, err := hj.Hijack()
	if err != nil {
		h.log.Info("relay hijack failed", "device", dev.ID, "err", err)
		return
	}
	defer client.Close()
	if _, err := buf.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	if err := buf.Flush(); err != nil {
		return
	}
	src := io.Reader(client)
	if buf.Reader.Buffered() > 0 {
		src = io.MultiReader(buf.Reader, client)
	}

	start := time.Now()
	var n atomic.Int64
	rate := &byteRate{n: bps}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	errc := make(chan error, 2)
	go func() {
		errc <- relayPump(ctx, remote, src, client, &n, idle, rate)
	}()
	go func() {
		errc <- relayPump(ctx, client, remote, remote, &n, idle, rate)
	}()
	<-errc
	stop()
	client.Close()
	remote.Close()
	<-errc
	h.log.Info("relay closed", "device", dev.ID, "space", hubID,
		"duration", time.Since(start).Round(time.Millisecond), "bytes", n.Load())
}

func relayPump(ctx context.Context, dst net.Conn, src io.Reader, readConn net.Conn, n *atomic.Int64, idle time.Duration, rate *byteRate) error {
	buf := make([]byte, 32*1024)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if idle > 0 && readConn != nil {
			_ = readConn.SetReadDeadline(time.Now().Add(idle))
		}
		nr, err := src.Read(buf)
		if nr > 0 {
			if rate != nil {
				rate.take(nr)
			}
			if idle > 0 {
				_ = dst.SetWriteDeadline(time.Now().Add(idle))
			}
			if _, werr := dst.Write(buf[:nr]); werr != nil {
				return werr
			}
			n.Add(int64(nr))
		}
		if err != nil {
			return err
		}
	}
}

// byteRate is a 1-second burst limiter; n is bytes per second.
type byteRate struct {
	n    int
	mu   sync.Mutex
	left int
	at   time.Time
}

func (b *byteRate) take(n int) {
	if b == nil || b.n <= 0 || n <= 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	if b.at.IsZero() {
		b.at, b.left = now, b.n
	}
	for n > 0 {
		if add := int(now.Sub(b.at).Nanoseconds() * int64(b.n) / int64(time.Second)); add > 0 {
			b.left += add
			if b.left > b.n {
				b.left = b.n
			}
			b.at = now
		}
		if b.left == 0 {
			wait := time.Second / time.Duration(b.n)
			if wait < time.Millisecond {
				wait = time.Millisecond
			}
			b.mu.Unlock()
			time.Sleep(wait)
			b.mu.Lock()
			now = time.Now()
			continue
		}
		chunk := n
		if chunk > b.left {
			chunk = b.left
		}
		b.left -= chunk
		n -= chunk
	}
}
