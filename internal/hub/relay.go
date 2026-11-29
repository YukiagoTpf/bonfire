package hub

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// CONNECT relay defaults (docs/spaces.md). Hub fields override when set.
const (
	defaultRelayMaxPerDevice = 4
	defaultRelayMaxPerSpace  = 8
	defaultRelayMaxTotal     = 64
	defaultRelayBytesPerSec  = 2 << 20
	defaultRelayIdle         = 60 * time.Second
)

func (h *Hub) relaySettings() (perDev, perSpace, maxTotal, bps int, idle time.Duration) {
	perDev, perSpace, maxTotal, bps, idle = defaultRelayMaxPerDevice, defaultRelayMaxPerSpace, defaultRelayMaxTotal, defaultRelayBytesPerSec, defaultRelayIdle
	if h.relayMaxPerDevice > 0 {
		perDev = h.relayMaxPerDevice
	}
	if h.relayMaxPerSpace > 0 {
		perSpace = h.relayMaxPerSpace
	}
	if h.relayMaxTotal > 0 {
		maxTotal = h.relayMaxTotal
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
	errRelayForbidden   = errors.New("space not configured")
	errRelayDown        = errors.New("space unreachable")
	errRelayBlockedAddr = errors.New("relay target address blocked")
)

const relayAuthenticate = `Basic realm="bonfire-relay"`
const maxProxyAuth = 4096

// relayHandle tracks one active CONNECT tunnel so revocation or shutdown can
// close both ends immediately.
type relayHandle struct {
	device string
	space  string
	mu     sync.Mutex
	stop   context.CancelFunc
	client net.Conn
	remote net.Conn
	closed bool
}

func (r *relayHandle) setConns(client, remote net.Conn) bool {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		if client != nil {
			client.Close()
		}
		if remote != nil {
			remote.Close()
		}
		return false
	}
	r.client, r.remote = client, remote
	r.mu.Unlock()
	return true
}

func (r *relayHandle) close() {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.closed = true
	stop, client, remote := r.stop, r.client, r.remote
	r.mu.Unlock()
	if stop != nil {
		stop()
	}
	if client != nil {
		client.Close()
	}
	if remote != nil {
		remote.Close()
	}
}

// relayGate counts and tracks active CONNECT tunnels per device, per space, and globally.
type relayGate struct {
	mu       sync.Mutex
	total    int
	device   map[string]int
	space    map[string]int
	byDevice map[string]map[*relayHandle]struct{}
}

func (g *relayGate) acquire(device, space string, maxDev, maxSpace, maxTotal int, stop context.CancelFunc) *relayHandle {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.device == nil {
		g.device = map[string]int{}
		g.space = map[string]int{}
		g.byDevice = map[string]map[*relayHandle]struct{}{}
	}
	if g.device[device] >= maxDev || g.space[space] >= maxSpace || g.total >= maxTotal {
		return nil
	}
	rh := &relayHandle{device: device, space: space, stop: stop}
	g.total++
	g.device[device]++
	g.space[space]++
	if g.byDevice[device] == nil {
		g.byDevice[device] = map[*relayHandle]struct{}{}
	}
	g.byDevice[device][rh] = struct{}{}
	return rh
}

func (g *relayGate) release(rh *relayHandle) {
	if rh == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if set := g.byDevice[rh.device]; set != nil {
		delete(set, rh)
		if len(set) == 0 {
			delete(g.byDevice, rh.device)
		}
	}
	if g.total > 0 {
		g.total--
	}
	if g.device[rh.device] > 0 {
		g.device[rh.device]--
		if g.device[rh.device] == 0 {
			delete(g.device, rh.device)
		}
	}
	if g.space[rh.space] > 0 {
		g.space[rh.space]--
		if g.space[rh.space] == 0 {
			delete(g.space, rh.space)
		}
	}
}

func (g *relayGate) closeDevice(device string) {
	g.mu.Lock()
	var list []*relayHandle
	for rh := range g.byDevice[device] {
		list = append(list, rh)
	}
	g.mu.Unlock()
	for _, rh := range list {
		rh.close()
	}
}

func (g *relayGate) closeSpace(space string) {
	if space == "" {
		return
	}
	g.mu.Lock()
	var list []*relayHandle
	for _, set := range g.byDevice {
		for rh := range set {
			if rh.space == space {
				list = append(list, rh)
			}
		}
	}
	g.mu.Unlock()
	for _, rh := range list {
		rh.close()
	}
}

func (g *relayGate) closeAll() {
	g.mu.Lock()
	var list []*relayHandle
	for _, set := range g.byDevice {
		for rh := range set {
			list = append(list, rh)
		}
	}
	g.mu.Unlock()
	for _, rh := range list {
		rh.close()
	}
}

func relayError(w http.ResponseWriter, status int, msg string) {
	if status == http.StatusProxyAuthRequired {
		w.Header().Set("Proxy-Authenticate", relayAuthenticate)
	}
	http.Error(w, msg, status)
}

// parseProxyAuth reads Proxy-Authorization: Basic base64("device_id:token")
// or Bonfire <token>. ok is false when the header is missing or malformed.
func parseProxyAuth(r *http.Request) (deviceID, token string, ok bool) {
	h := r.Header.Get("Proxy-Authorization")
	if h == "" || len(h) > maxProxyAuth {
		return "", "", false
	}
	if t, cut := strings.CutPrefix(h, "Bonfire "); cut {
		t = strings.TrimSpace(t)
		if t == "" {
			return "", "", false
		}
		return "", t, true
	}
	raw, cut := strings.CutPrefix(h, "Basic ")
	if !cut {
		return "", "", false
	}
	raw = strings.TrimSpace(raw)
	b, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(b) == 0 || len(b) > 1024 {
		return "", "", false
	}
	id, tok, found := strings.Cut(string(b), ":")
	if !found || id == "" || tok == "" {
		return "", "", false
	}
	return id, tok, true
}

func relayAuthority(r *http.Request) (host, port string, ok bool) {
	host = r.URL.Host
	if host == "" {
		host = r.Host
	}
	host = strings.TrimSuffix(host, ".")
	if host == "" || len(host) > 253 {
		return "", "", false
	}
	if h, p, err := net.SplitHostPort(host); err == nil {
		host, port = strings.TrimSuffix(h, "."), p
	} else {
		port = "443"
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return "", "", false
	}
	return strings.ToLower(host), strconv.Itoa(n), true
}

// relayTCPAddr is host:port of a hub URL for a raw TCP dial (the inner TLS
// is the client's).
func relayTCPAddr(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", errRelayForbidden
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

func relayTargetMatch(remoteID, rawURL, host, port string) bool {
	if remoteID != "" && strings.EqualFold(host, remoteID) && port == "443" {
		return true
	}
	if rawURL == "" {
		return false
	}
	addr, err := relayTCPAddr(rawURL)
	if err != nil {
		return false
	}
	h, p, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	return strings.EqualFold(strings.TrimSuffix(h, "."), host) && p == port
}

type relayTarget struct {
	dial          string
	space         string
	configuredURL string
	tailcat       bool
}

func (h *Hub) lookupRelay(host, port string) (relayTarget, error) {
	type cand struct {
		name, url, remoteID, relayAddr string
		welcomed, tailcat              bool
	}
	h.mu.Lock()
	var cs []cand
	for _, u := range h.uplinks {
		if !u.cfg.Relay {
			continue
		}
		cs = append(cs, cand{u.cfg.Name, u.cfg.URL, u.remoteID, u.relayAddr, u.welcomed, u.cfg.Tailcat != nil})
	}
	h.mu.Unlock()
	for _, c := range cs {
		if !relayTargetMatch(c.remoteID, c.url, host, port) {
			continue
		}
		row, rerr := h.store.Link(c.name)
		if rerr != nil {
			h.log.Warn("reading link for relay failed", "link", c.name, "err", rerr)
			return relayTarget{}, errRelayDown
		}
		if row.Off || row.Status == LinkDropped || row.Status == LinkRevoked {
			return relayTarget{}, errRelayForbidden
		}
		var space string
		switch {
		case c.remoteID != "" && validID(c.remoteID):
			space = c.remoteID
		case c.name != "":
			space = strings.ToLower(c.name)
		default:
			space = strings.ToLower(host)
		}
		if !c.welcomed || c.relayAddr == "" {
			return relayTarget{space: space}, errRelayDown
		}
		return relayTarget{dial: c.relayAddr, space: space, configuredURL: c.url, tailcat: c.tailcat}, nil
	}
	return relayTarget{}, errRelayForbidden
}

func isBlockedRelayIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() {
		return true
	}
	return ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast()
}

func configuredLiteralAddr(rawURL string) (netip.Addr, string, bool) {
	addr, err := relayTCPAddr(rawURL)
	if err != nil {
		return netip.Addr{}, "", false
	}
	h, p, err := net.SplitHostPort(addr)
	if err != nil {
		return netip.Addr{}, "", false
	}
	ip, err := netip.ParseAddr(h)
	if err != nil {
		return netip.Addr{}, "", false
	}
	return ip.Unmap(), p, true
}

func allowConfiguredLocalAddr(t relayTarget, ip netip.Addr, port string) bool {
	if t.tailcat {
		// Tailcat intentionally binds a local loopback forwarder (127.0.0.1:<ephemeral>).
		return ip.Unmap().IsLoopback()
	}
	if t.configuredURL == "" {
		// Synthetic test uplinks created via addRelayForTest set relayAddr directly.
		return true
	}
	cfgIP, cfgPort, ok := configuredLiteralAddr(t.configuredURL)
	return ok && cfgIP == ip.Unmap() && cfgPort == port
}

// dialRelay resolves a hostname at most once, rejects loopback/link-local/
// unspecified/multicast targets unless the link itself was explicitly
// configured with that exact address, and dials the validated IP directly so
// DNS rebinding cannot occur between check and dial.
func (h *Hub) dialRelay(ctx context.Context, t relayTarget) (net.Conn, error) {
	host, port, err := net.SplitHostPort(t.dial)
	if err != nil {
		return nil, err
	}
	dialLiteral := func(ip netip.Addr, allowLocal bool) (net.Conn, error) {
		addr := net.JoinHostPort(ip.Unmap().String(), port)
		if h.relayDial != nil {
			return h.relayDial(ctx, "tcp", addr)
		}
		d := net.Dialer{
			Control: func(network, address string, c syscall.RawConn) error {
				if allowLocal {
					return nil
				}
				ap, err := netip.ParseAddrPort(address)
				if err != nil || isBlockedRelayIP(ap.Addr()) {
					return errRelayBlockedAddr
				}
				return nil
			},
		}
		return d.DialContext(ctx, "tcp", addr)
	}

	if ip, perr := netip.ParseAddr(host); perr == nil {
		allowLocal := allowConfiguredLocalAddr(t, ip, port)
		if isBlockedRelayIP(ip) && !allowLocal {
			h.log.Warn("refusing relay dial to blocked address", "space", t.space)
			return nil, errRelayBlockedAddr
		}
		return dialLiteral(ip, allowLocal)
	}

	lookup := h.relayLookup
	if lookup == nil {
		lookup = func(ctx context.Context, name string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", name)
		}
	}
	ips, err := lookup(ctx, host)
	if err != nil {
		return nil, err
	}
	var allowed []netip.Addr
	for _, ip := range ips {
		if !isBlockedRelayIP(ip) {
			allowed = append(allowed, ip.Unmap())
		}
	}
	if len(allowed) == 0 {
		h.log.Warn("refusing relay dial: target resolved only to blocked addresses", "space", t.space)
		return nil, errRelayBlockedAddr
	}
	var lastErr error
	for _, ip := range allowed {
		c, derr := dialLiteral(ip, false)
		if derr == nil {
			return c, nil
		}
		lastErr = derr
	}
	return nil, lastErr
}

// relay is HTTP CONNECT on the hub's TLS listener: a standard HTTPS proxy
// so URLSession / OkHttp / Electron can use this hub as a proxy.
func (s *server) relay(w http.ResponseWriter, r *http.Request) {
	h := s.hub
	ip := s.clientIP(r)
	wantID, token, ok := parseProxyAuth(r)
	if !ok {
		if s.fails.blocked(ip) {
			relayError(w, http.StatusTooManyRequests, "too many attempts")
			return
		}
		s.fails.fail(ip)
		relayError(w, http.StatusProxyAuthRequired, "proxy authentication required")
		return
	}
	dev, err := h.store.DeviceByToken(token)
	switch {
	case err != nil && !errors.Is(err, ErrRevoked):
		h.log.Error("relay token lookup failed", "err", err)
		relayError(w, http.StatusInternalServerError, "internal error")
		return
	case dev == nil && !errors.Is(err, ErrRevoked):
		if s.fails.blocked(ip) {
			relayError(w, http.StatusTooManyRequests, "too many attempts")
			return
		}
		s.fails.failGuess(ip)
		relayError(w, http.StatusProxyAuthRequired, "proxy authentication required")
		return
	case dev != nil && wantID != "" && wantID != dev.ID:
		if s.fails.blocked(ip) {
			relayError(w, http.StatusTooManyRequests, "too many attempts")
			return
		}
		s.fails.failGuess(ip)
		relayError(w, http.StatusProxyAuthRequired, "proxy authentication required")
		return
	case errors.Is(err, ErrRevoked):
		if s.fails.blocked(ip) {
			relayError(w, http.StatusTooManyRequests, "too many attempts")
			return
		}
		relayError(w, http.StatusProxyAuthRequired, "proxy authentication required")
		return
	case dev.Role != pb.DeviceRole_DEVICE_ROLE_OWNER && dev.Role != pb.DeviceRole_DEVICE_ROLE_LIMITED:
		s.fails.fail(ip)
		relayError(w, http.StatusProxyAuthRequired, "proxy authentication required")
		return
	}
	s.fails.ok(ip)
	host, port, ok := relayAuthority(r)
	if !ok {
		relayError(w, http.StatusForbidden, "space not configured")
		return
	}
	target, err := h.lookupRelay(host, port)
	switch {
	case errors.Is(err, errRelayForbidden):
		relayError(w, http.StatusForbidden, "space not configured")
		return
	case err != nil:
		relayError(w, http.StatusBadGateway, "space unreachable")
		return
	}
	hubID := target.space
	perDev, perSpace, maxTotal, bps, idle := h.relaySettings()
	ctx, stop := context.WithCancel(r.Context())
	defer stop()
	rh := h.relays.acquire(dev.ID, hubID, perDev, perSpace, maxTotal, stop)
	if rh == nil {
		relayError(w, http.StatusTooManyRequests, "too many relays")
		return
	}
	h.serving.Add(1)
	defer h.serving.Done()
	defer h.relays.release(rh)
	defer rh.close()
	stopWatch := context.AfterFunc(ctx, rh.close)
	defer stopWatch()

	dctx, cancel := context.WithTimeout(ctx, callTimeout)
	remote, err := h.dialRelay(dctx, target)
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
	if !rh.setConns(client, remote) {
		return
	}
	if idle > 0 {
		_ = client.SetWriteDeadline(time.Now().Add(idle))
	}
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
	errc := make(chan error, 2)
	go func() {
		errc <- relayPump(ctx, remote, src, client, &n, idle, rate)
	}()
	go func() {
		errc <- relayPump(ctx, client, remote, remote, &n, idle, rate)
	}()
	<-errc
	rh.close()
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
				if rerr := rate.take(ctx, nr); rerr != nil {
					return rerr
				}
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

func (b *byteRate) take(ctx context.Context, n int) error {
	if b == nil || b.n <= 0 || n <= 0 {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	if b.at.IsZero() {
		b.at, b.left = now, b.n
	}
	for n > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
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
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				b.mu.Lock()
				return ctx.Err()
			case <-timer.C:
			}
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
	return nil
}
