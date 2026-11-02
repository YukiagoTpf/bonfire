package daemon

import (
	"context"
	"log/slog"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Port forwarding (docs/protocol.md §9.6): a phone's connection to a port
// on this machine (in this environment), through the hub.
const (
	// Unacknowledged bytes towards the phone, at most: the hub holds no
	// more than this for a slow one.
	tunnelWindow = 256 << 10
	tunnelChunk  = 32 << 10
	tunnelDial   = 5 * time.Second
	// Bytes for the local server waiting to be written, in chunks.
	tunnelBacklog = 64
)

// Tunnels are the environment's forwarded connections.
type Tunnels struct {
	log  *slog.Logger
	dial func(ctx context.Context, port uint32) (net.Conn, error)
	off  bool

	mu    sync.Mutex
	up    Uplink
	conns map[string]*tunnelConn
}

type tunnelConn struct {
	id     string
	conn   net.Conn
	writes chan []byte

	mu     sync.Mutex
	cond   *sync.Cond
	sent   uint64
	acked  uint64
	closed bool
}

// NewTunnels forwards to the loopback address; off refuses (policy
// disable_port_forward).
func NewTunnels(off bool, log *slog.Logger) *Tunnels {
	if log == nil {
		log = slog.Default()
	}
	return &Tunnels{log: log, off: off, conns: map[string]*tunnelConn{}, dial: dialLoopback}
}

// dialLoopback tries 127.0.0.1, then ::1: a dev server listening on
// "localhost" may have only one of them.
func dialLoopback(ctx context.Context, port uint32) (net.Conn, error) {
	d := net.Dialer{Timeout: tunnelDial}
	p := strconv.Itoa(int(port))
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", p))
	if err == nil {
		return conn, nil
	}
	if c6, err6 := d.DialContext(ctx, "tcp", net.JoinHostPort("::1", p)); err6 == nil {
		return c6, nil
	}
	return nil, err
}

// SetUplink follows the hub connection; without one every tunnel ends.
func (t *Tunnels) SetUplink(up Uplink) {
	t.mu.Lock()
	t.up = up
	var gone []*tunnelConn
	if up == nil {
		for id, c := range t.conns {
			gone = append(gone, c)
			delete(t.conns, id)
		}
	}
	t.mu.Unlock()
	for _, c := range gone {
		c.close()
	}
}

// Open connects to the port and starts passing bytes.
func (t *Tunnels) Open(ctx context.Context, m *pb.TunnelOpen) error {
	if t.off {
		return protocol.Errorf(protocol.CodeForbidden, "port forwarding is off on this machine")
	}
	conn, err := t.dial(ctx, m.GetPort())
	if err != nil {
		return protocol.Errorf(protocol.CodeNotFound, "nothing answers on port %d: %v", m.GetPort(), err)
	}
	c := &tunnelConn{id: m.GetTunnelId(), conn: conn, writes: make(chan []byte, tunnelBacklog)}
	c.cond = sync.NewCond(&c.mu)
	t.mu.Lock()
	up := t.up
	if up == nil || t.conns[c.id] != nil {
		t.mu.Unlock()
		conn.Close()
		return protocol.Errorf(protocol.CodeInternal, "cannot open this tunnel now")
	}
	t.conns[c.id] = c
	t.mu.Unlock()
	go t.read(c, up)
	go c.write()
	t.log.Info("tunnel open", "port", m.GetPort(), "tunnel", c.id)
	return nil
}

// read passes the local server's bytes to the phone, within the window.
func (t *Tunnels) read(c *tunnelConn, up Uplink) {
	reason := "closed"
	buf := make([]byte, tunnelChunk)
	for {
		n, err := c.conn.Read(buf)
		if n > 0 {
			c.mu.Lock()
			for !c.closed && c.sent-c.acked >= tunnelWindow {
				c.cond.Wait()
			}
			gone := c.closed
			c.sent += uint64(n)
			c.mu.Unlock()
			if gone {
				return
			}
			data := append([]byte(nil), buf[:n]...)
			ctx, cancel := context.WithTimeout(context.Background(), notifyTimeout)
			err := up.Notify(ctx, &pb.Envelope{Body: &pb.Envelope_TunnelData{TunnelData: &pb.TunnelData{TunnelId: c.id, Data: data}}})
			cancel()
			if err != nil {
				reason = "hub gone"
				break
			}
		}
		if err != nil {
			break
		}
	}
	if t.forget(c.id) {
		ctx, cancel := context.WithTimeout(context.Background(), notifyTimeout)
		up.Notify(ctx, &pb.Envelope{Body: &pb.Envelope_TunnelClose{TunnelClose: &pb.TunnelClose{TunnelId: c.id, Reason: reason}}})
		cancel()
	}
	c.close()
}

// write passes the phone's bytes to the local server, in order.
func (c *tunnelConn) write() {
	for b := range c.writes {
		if _, err := c.conn.Write(b); err != nil {
			c.conn.Close() // read ends and says so
			for range c.writes {
			}
			return
		}
	}
}

func (c *tunnelConn) close() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	close(c.writes)
	c.cond.Broadcast()
	c.mu.Unlock()
	c.conn.Close()
}

// forget drops a tunnel, reporting whether it was still known.
func (t *Tunnels) forget(id string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	_, ok := t.conns[id]
	delete(t.conns, id)
	return ok
}

func (t *Tunnels) get(id string) *tunnelConn {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.conns[id]
}

// Data queues the phone's bytes for the local server.
func (t *Tunnels) Data(m *pb.TunnelData) {
	c := t.get(m.GetTunnelId())
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	select {
	case c.writes <- m.GetData():
	default:
		// The local server does not keep up; better end than stall the hub
		// connection.
		t.log.Warn("tunnel backlog full; closing", "tunnel", c.id)
		go c.conn.Close()
	}
}

// Ack lets more bytes go to the phone.
func (t *Tunnels) Ack(m *pb.TunnelAck) {
	if c := t.get(m.GetTunnelId()); c != nil {
		c.mu.Lock()
		if m.GetReceived() > c.acked {
			c.acked = m.GetReceived()
		}
		c.cond.Broadcast()
		c.mu.Unlock()
	}
}

// Close ends a tunnel the phone closed.
func (t *Tunnels) Close(m *pb.TunnelClose) {
	if c := t.get(m.GetTunnelId()); c != nil && t.forget(c.id) {
		c.close()
	}
}
