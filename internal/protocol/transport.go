package protocol

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/coder/websocket"
)

// WebSocket close codes, see docs/protocol.md §3.3.
const (
	CloseVersion    websocket.StatusCode = 4400
	CloseAuth       websocket.StatusCode = 4401
	CloseReplaced   websocket.StatusCode = 4409
	CloseRevoked    websocket.StatusCode = 4410
	CloseTooMany    websocket.StatusCode = 4429
	CloseOverloaded websocket.StatusCode = websocket.StatusTryAgainLater
)

// WebSocket adapts a websocket connection carrying binary frames.
type WebSocket struct {
	C *websocket.Conn
}

// NewWebSocket sets the read limit and wraps c.
func NewWebSocket(c *websocket.Conn) *WebSocket {
	c.SetReadLimit(2 * MaxFrameBytes)
	return &WebSocket{C: c}
}

func (w *WebSocket) ReadFrame(ctx context.Context) ([]byte, error) {
	for {
		typ, data, err := w.C.Read(ctx)
		if err != nil {
			return nil, err
		}
		if typ == websocket.MessageBinary {
			return data, nil
		}
	}
}

func (w *WebSocket) WriteFrame(ctx context.Context, frame []byte) error {
	return w.C.Write(ctx, websocket.MessageBinary, frame)
}

func (w *WebSocket) Close(reason string) error {
	return w.C.Close(websocket.StatusNormalClosure, reason)
}

// CloseWith closes with a Bonfire close code.
func (w *WebSocket) CloseWith(code websocket.StatusCode, reason string) error {
	return w.C.Close(code, reason)
}

// Stream frames envelopes on a byte stream with a 4-byte big-endian length
// prefix. Used between a Windows daemon and its WSL environment (stdio).
type Stream struct {
	r       *bufio.Reader
	w       io.Writer
	closer  io.Closer
	writeMu sync.Mutex
}

// NewStream wraps a reader and a writer; closer may be nil.
func NewStream(r io.Reader, w io.Writer, closer io.Closer) *Stream {
	return &Stream{r: bufio.NewReader(r), w: w, closer: closer}
}

func (s *Stream) ReadFrame(ctx context.Context) ([]byte, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(s.r, hdr[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n > 2*MaxFrameBytes {
		return nil, fmt.Errorf("frame of %d bytes exceeds limit", n)
	}
	frame := make([]byte, n)
	if _, err := io.ReadFull(s.r, frame); err != nil {
		return nil, err
	}
	return frame, nil
}

func (s *Stream) WriteFrame(ctx context.Context, frame []byte) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(frame)))
	if _, err := s.w.Write(hdr[:]); err != nil {
		return err
	}
	_, err := s.w.Write(frame)
	return err
}

func (s *Stream) Close(string) error {
	if s.closer == nil {
		return nil
	}
	return s.closer.Close()
}

// Pipe returns two connected in-memory transports, for tests.
func Pipe() (Transport, Transport) {
	a, b := make(chan []byte, 64), make(chan []byte, 64)
	done := make(chan struct{})
	var once sync.Once
	closeFn := func() { once.Do(func() { close(done) }) }
	return &pipeEnd{in: a, out: b, done: done, close: closeFn},
		&pipeEnd{in: b, out: a, done: done, close: closeFn}
}

type pipeEnd struct {
	in, out chan []byte
	done    chan struct{}
	close   func()
}

var errPipeClosed = errors.New("pipe closed")

func (p *pipeEnd) ReadFrame(ctx context.Context) ([]byte, error) {
	select {
	case f := <-p.in:
		return f, nil
	case <-p.done:
		return nil, errPipeClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (p *pipeEnd) WriteFrame(ctx context.Context, frame []byte) error {
	select {
	case p.out <- append([]byte(nil), frame...):
		return nil
	case <-p.done:
		return errPipeClosed
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *pipeEnd) Close(string) error {
	p.close()
	return nil
}
