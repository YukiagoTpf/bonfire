package hub

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// BehindProxy tells the hub it serves plain HTTP behind a proxy on the
// same machine that does TLS, like cloudflared or nginx (tls.mode =
// "proxy", docs/architecture.md §13.1). Requests from a loopback address
// then count under the client address the proxy puts in header, e.g.
// CF-Connecting-IP; and links the hub hands out are https. Call it before
// Handler.
func (h *Hub) BehindProxy(header string) {
	h.proxied = true
	h.proxyHeader = http.CanonicalHeaderKey(strings.TrimSpace(header))
}

// clientIP is the address failures are counted and logged under: the
// peer's, or behind a proxy on this machine the client's from the proxy's
// header. The header is read only from loopback connections: anyone can
// send it, only the proxy can connect from there.
func (s *server) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if !s.hub.proxied || s.hub.proxyHeader == "" {
		return host
	}
	if peer, err := netip.ParseAddr(host); err != nil || !peer.Unmap().IsLoopback() {
		return host
	}
	// A list (X-Forwarded-For): the proxy appends what it saw last.
	vals := r.Header.Values(s.hub.proxyHeader)
	if len(vals) == 0 {
		return host
	}
	v := vals[len(vals)-1]
	if i := strings.LastIndexByte(v, ','); i >= 0 {
		v = v[i+1:]
	}
	a, err := netip.ParseAddr(strings.TrimSpace(v))
	if err != nil {
		return host
	}
	return a.Unmap().String()
}

// scheme is how clients reached the hub: behind a proxy, the proxy did
// the TLS.
func (s *server) scheme(r *http.Request) string {
	if r.TLS != nil || s.hub.proxied {
		return "https"
	}
	return "http"
}

// secureWebSocket verifies the connections allowed to carry plugin secrets.
// A TLS-terminating proxy must be local and overwrite the scheme header.
func (s *server) secureWebSocket(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if !s.hub.proxied {
		return false
	}
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	values := r.Header.Values("X-Forwarded-Proto")
	return err == nil && peer.Addr().Unmap().IsLoopback() && len(values) == 1 && values[0] == "https"
}
