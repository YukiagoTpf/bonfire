package hub

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// What the hub logs about each connection, to find out why apps lose it
// (docs/protocol.md §3.5).
const (
	// Frames above this are logged: iOS apps before the fix could not
	// take a WebSocket message over 1 MiB and dropped the connection.
	bigFrame = 1 << 20
	// A pong slower than this is logged.
	slowPong = 5 * time.Second
	// Drops an app reports in one hello, and the length of their texts.
	maxDrops    = 10
	maxDropText = 200
)

// meter is a connection's transport, counting its traffic for the line
// logged when it ends.
type meter struct {
	protocol.Transport
	log    *slog.Logger
	ip     string
	opened time.Time

	in, out  atomic.Int64
	outBytes atomic.Int64
	maxOut   atomic.Int64
	lastIn   atomic.Int64 // unix nanoseconds
	lastPong atomic.Int64 // unix nanoseconds
	rtt      atomic.Int64
	maxRTT   atomic.Int64
	// Why the hub ended it; the first reason wins.
	why atomic.Pointer[string]

	mu    sync.Mutex
	notes []any
}

func newMeter(t protocol.Transport, log *slog.Logger, ip string) *meter {
	return &meter{Transport: t, log: log, ip: ip, opened: time.Now()}
}

func (m *meter) ReadFrame(ctx context.Context) ([]byte, error) {
	f, err := m.Transport.ReadFrame(ctx)
	if err == nil {
		m.in.Add(1)
		m.lastIn.Store(time.Now().UnixNano())
	}
	return f, err
}

func (m *meter) WriteFrame(ctx context.Context, f []byte) error {
	n := int64(len(f))
	m.out.Add(1)
	m.outBytes.Add(n)
	raise(&m.maxOut, n)
	if n > bigFrame {
		m.log.Warn("big frame", "bytes", n, "body", frameBody(f))
	}
	return m.Transport.WriteFrame(ctx, f)
}

// Close and CloseWith are the hub ending the connection.
func (m *meter) Close(reason string) error {
	m.ended(reason)
	return m.Transport.Close(reason)
}

func (m *meter) CloseWith(code websocketCode, reason string) error {
	m.ended(fmt.Sprintf("%s (%d)", reason, code))
	if cc, ok := m.Transport.(codeCloser); ok {
		return cc.CloseWith(code, reason)
	}
	return nil
}

func (m *meter) ended(reason string) { m.why.CompareAndSwap(nil, &reason) }

// pong records a ping's round trip.
func (m *meter) pong(rtt time.Duration) {
	m.lastPong.Store(time.Now().UnixNano())
	m.rtt.Store(int64(rtt))
	raise(&m.maxRTT, int64(rtt))
	if rtt > slowPong {
		m.log.Info("slow pong", "rtt", rtt.Round(time.Millisecond))
	}
}

// note adds to the closing line, e.g. the app's platform.
func (m *meter) note(attrs ...any) {
	m.mu.Lock()
	m.notes = append(m.notes, attrs...)
	m.mu.Unlock()
}

// closed logs how the connection ended; err is what ended its reading.
func (m *meter) closed(kind string, err error) {
	now := time.Now()
	ago := func(ns int64) any {
		if ns == 0 {
			return "never"
		}
		return now.Sub(time.Unix(0, ns)).Round(time.Second)
	}
	attrs := []any{
		"kind", kind, "ip", m.ip, "lasted", now.Sub(m.opened).Round(time.Second), "why", m.reason(err),
		"quiet", ago(m.lastIn.Load()), "pong_ago", ago(m.lastPong.Load()),
		"rtt", time.Duration(m.rtt.Load()).Round(time.Millisecond), "max_rtt", time.Duration(m.maxRTT.Load()).Round(time.Millisecond),
		"in", m.in.Load(), "out", m.out.Load(), "out_bytes", m.outBytes.Load(), "max_out", m.maxOut.Load(),
	}
	m.mu.Lock()
	attrs = append(attrs, m.notes...)
	m.mu.Unlock()
	m.log.Info("link closed", attrs...)
}

// reason says who ended the connection and how.
func (m *meter) reason(err error) string {
	if p := m.why.Load(); p != nil {
		return "hub: " + *p
	}
	var ce websocket.CloseError
	if errors.As(err, &ce) {
		return fmt.Sprintf("peer closed %d %q", int(ce.Code), ce.Reason)
	}
	if err == nil {
		return "unknown"
	}
	return err.Error()
}

func raise(v *atomic.Int64, n int64) {
	for {
		old := v.Load()
		if n <= old || v.CompareAndSwap(old, n) {
			return
		}
	}
}

// frameBody names a frame's message, e.g. "session_items".
func frameBody(f []byte) string {
	env := &pb.Envelope{}
	if proto.Unmarshal(f, env) != nil {
		return "unreadable"
	}
	r := env.ProtoReflect()
	if fd := r.WhichOneof(r.Descriptor().Oneofs().ByName("body")); fd != nil {
		return string(fd.Name())
	}
	if env.Error != nil {
		return "error"
	}
	return "none"
}

// logDrops logs how the app says its earlier connections ended.
func logDrops(log *slog.Logger, drops []*pb.LinkDrop, now time.Time) {
	if len(drops) > maxDrops {
		drops = drops[len(drops)-maxDrops:]
	}
	for _, d := range drops {
		closed := time.UnixMilli(d.ClosedAt)
		log.Info("app drop",
			"conn", d.Conn, "ago", now.Sub(closed).Round(time.Second), "lasted", closed.Sub(time.UnixMilli(d.OpenedAt)).Round(time.Second),
			"reason", logText(d.Reason), "code", d.CloseCode, "network", logText(d.Network), "foreground", d.Foreground, "welcomed", d.Welcomed)
	}
}

// logText shortens what an app sends before it goes into the log.
func logText(s string) string {
	s = strings.ToValidUTF8(s, "?")
	if len(s) <= maxDropText {
		return s
	}
	cut := maxDropText
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}
