// Package protocol carries Bonfire envelopes over a framed transport and pairs
// requests with replies (docs/protocol.md §2).
package protocol

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Version is the protocol major version.
const Version = 1

// MaxFrameBytes is the largest envelope we send or accept.
const MaxFrameBytes = 2 << 20

// Transport moves whole frames. Implementations must allow one concurrent
// reader and one concurrent writer.
type Transport interface {
	ReadFrame(ctx context.Context) ([]byte, error)
	WriteFrame(ctx context.Context, frame []byte) error
	Close(reason string) error
}

// Handler serves what the peer sends. Requests run concurrently, each in its
// own goroutine; events are delivered one at a time in arrival order.
type Handler interface {
	// HandleRequest returns the reply body (an Envelope with only Body set)
	// or an error, which is sent back as an error reply.
	HandleRequest(ctx context.Context, req *pb.Envelope) (*pb.Envelope, error)
	HandleEvent(ctx context.Context, ev *pb.Envelope)
}

// Conn is one protocol connection.
type Conn struct {
	t       Transport
	h       Handler
	log     *slog.Logger
	nextID  atomic.Uint64
	writeMu sync.Mutex

	mu      sync.Mutex
	pending map[uint64]chan *pb.Envelope
	closed  bool
	err     error

	done chan struct{}
}

// NewConn wraps a transport. Call Run to start reading.
func NewConn(t Transport, h Handler, log *slog.Logger) *Conn {
	if log == nil {
		log = slog.Default()
	}
	return &Conn{
		t:       t,
		h:       h,
		log:     log,
		pending: make(map[uint64]chan *pb.Envelope),
		done:    make(chan struct{}),
	}
}

// Run reads frames until the transport fails or ctx ends, then closes the
// connection and fails all pending calls.
func (c *Conn) Run(ctx context.Context) error {
	var reqs sync.WaitGroup
	defer reqs.Wait()
	// Cancel before waiting so handlers blocked on ctx return.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	for {
		frame, err := c.t.ReadFrame(ctx)
		if err != nil {
			c.shutdown(fmt.Errorf("read: %w", err))
			return err
		}
		env := &pb.Envelope{}
		if err := proto.Unmarshal(frame, env); err != nil {
			c.log.Warn("dropping malformed frame", "err", err)
			continue
		}
		switch {
		case env.GetReplyTo() != 0:
			c.deliverReply(env)
		case env.GetId() != 0:
			reqs.Add(1)
			go func() {
				defer reqs.Done()
				c.serve(ctx, env)
			}()
		default:
			c.h.HandleEvent(ctx, env)
		}
	}
}

func (c *Conn) serve(ctx context.Context, req *pb.Envelope) {
	reply, err := c.h.HandleRequest(ctx, req)
	out := &pb.Envelope{V: Version, ReplyTo: req.GetId()}
	switch {
	case err != nil:
		if CodeOf(err) == "" {
			c.log.Error("request failed", "id", req.GetId(), "body", bodyName(req), "err", err)
		}
		out.Error = toWire(err)
	case reply == nil || reply.Body == nil:
		out.Body = &pb.Envelope_Ok{Ok: &pb.Ok{}}
	default:
		out.Body = reply.Body
	}
	if err := c.write(ctx, out); err != nil {
		c.log.Debug("reply not sent", "id", req.GetId(), "err", err)
		return
	}
	// A handler may queue follow-up events once its reply is on the wire.
	if h, ok := c.h.(interface{ ReplySent(*pb.Envelope) }); ok {
		h.ReplySent(out)
	}
}

func (c *Conn) deliverReply(env *pb.Envelope) {
	c.mu.Lock()
	ch, ok := c.pending[env.GetReplyTo()]
	delete(c.pending, env.GetReplyTo())
	c.mu.Unlock()
	if !ok {
		c.log.Debug("reply to unknown request", "reply_to", env.GetReplyTo())
		return
	}
	ch <- env
}

// Call sends a request and waits for the reply. The returned envelope has a
// body; error replies come back as *Error.
func (c *Conn) Call(ctx context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	id := c.nextID.Add(1)
	ch := make(chan *pb.Envelope, 1)
	c.mu.Lock()
	if c.closed {
		err := c.err
		c.mu.Unlock()
		return nil, disconnected(err, false)
	}
	c.pending[id] = ch
	c.mu.Unlock()

	out := proto.Clone(req).(*pb.Envelope)
	out.V, out.Id, out.ReplyTo = Version, id, 0
	if err := c.write(ctx, out); err != nil {
		c.forget(id)
		return nil, err
	}
	select {
	case reply := <-ch:
		if reply.GetError() != nil {
			return nil, &Error{Msg: reply.GetError()}
		}
		return reply, nil
	case <-ctx.Done():
		c.forget(id)
		return nil, ctx.Err()
	case <-c.done:
		return nil, disconnected(c.closeErr(), true)
	}
}

// Notify sends an event.
func (c *Conn) Notify(ctx context.Context, ev *pb.Envelope) error {
	out := proto.Clone(ev).(*pb.Envelope)
	out.V, out.Id, out.ReplyTo = Version, 0, 0
	return c.write(ctx, out)
}

// Close closes the connection; Run returns soon after.
func (c *Conn) Close(reason string) error {
	c.shutdown(errors.New(reason))
	return c.t.Close(reason)
}

// Done is closed when the connection is gone.
func (c *Conn) Done() <-chan struct{} { return c.done }

func (c *Conn) write(ctx context.Context, env *pb.Envelope) error {
	frame, err := proto.Marshal(env)
	if err != nil {
		return fmt.Errorf("marshal: %w", err)
	}
	if len(frame) > MaxFrameBytes {
		return Errorf(CodeTooLarge, "frame of %d bytes", len(frame))
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if err := c.t.WriteFrame(ctx, frame); err != nil {
		return disconnected(err, false)
	}
	return nil
}

func (c *Conn) forget(id uint64) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

func (c *Conn) shutdown(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	c.closed, c.err = true, err
	close(c.done)
}

func (c *Conn) closeErr() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

func disconnected(cause error, inFlight bool) *Error {
	msg := "connection closed"
	if cause != nil {
		msg = cause.Error()
	}
	return &Error{Msg: &pb.Error{Code: CodeDisconnected, Message: msg, InFlight: inFlight}}
}

func bodyName(env *pb.Envelope) string {
	if env.Body == nil {
		return "none"
	}
	return fmt.Sprintf("%T", env.Body)
}
