package runtimetest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// ReplayExecStream implements runtime.ExecStream using the same JSONL
// RecordingEntry format as ReplayTransport ({"t":<ms>,"dir":"out"|"in"|"err","line":"..."}).
// It supports strict write verification (canonical JSON equality + optional
// canonicalizer) and deterministic line-by-line stdout replay with captured stderr.
type ReplayExecStream struct {
	mu           sync.Mutex
	entries      []RecordingEntry
	entryIdx     int
	stdoutQueue  [][]byte
	stderrBuf    bytes.Buffer
	writes       [][]byte
	stdinClosed  bool
	closed       bool
	exited       bool
	strict       bool
	canonicalize func(any) any
	strictErrors []error
	onWrite      func(p []byte, s *ReplayExecStream)
	notify       chan struct{}
	closeDone    chan struct{}
}

// NewReplayExecStream constructs a ReplayExecStream preloaded with recording
// entries (using the same JSONL format as ReplayTransport).
func NewReplayExecStream(entries ...RecordingEntry) *ReplayExecStream {
	s := &ReplayExecStream{
		entries:   append([]RecordingEntry(nil), entries...),
		notify:    make(chan struct{}),
		closeDone: make(chan struct{}),
	}
	s.emitUntilBarrierLocked()
	return s
}

func (s *ReplayExecStream) broadcastLocked() {
	close(s.notify)
	s.notify = make(chan struct{})
}

func (s *ReplayExecStream) emitUntilBarrierLocked() {
	emitted := false
	for s.entryIdx < len(s.entries) {
		e := s.entries[s.entryIdx]
		if e.Dir == "out" {
			break
		}
		s.entryIdx++
		switch e.Dir {
		case "in":
			s.stdoutQueue = append(s.stdoutQueue, []byte(e.Line))
			emitted = true
		case "err":
			s.stderrBuf.WriteString(e.Line)
			s.stderrBuf.WriteByte('\n')
		}
	}
	if emitted {
		s.broadcastLocked()
	}
}

// SetStrict enables or disables strict write verification against recorded
// "out" entries, matching ReplayTransport.SetStrict semantics.
func (s *ReplayExecStream) SetStrict(on bool) {
	s.mu.Lock()
	s.strict = on
	s.mu.Unlock()
}

// SetCanonicalize registers an optional JSON normalizer applied to both actual
// and expected JSON writes in strict mode.
func (s *ReplayExecStream) SetCanonicalize(fn func(any) any) {
	s.mu.Lock()
	s.canonicalize = fn
	s.mu.Unlock()
}

// SetOnWrite registers an optional callback invoked after each Write.
func (s *ReplayExecStream) SetOnWrite(fn func(p []byte, s *ReplayExecStream)) {
	s.mu.Lock()
	s.onWrite = fn
	s.mu.Unlock()
}

// StrictErrors returns a copy of all strict-mode write mismatches recorded on
// this stream.
func (s *ReplayExecStream) StrictErrors() []error {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]error, len(s.strictErrors))
	copy(out, s.strictErrors)
	return out
}

// Write verifies (when strict) and records one stdin write, advancing the
// recording past the next "out" barrier and releasing following "in"/"err" entries.
func (s *ReplayExecStream) Write(ctx context.Context, p []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cp := make([]byte, len(p))
	copy(cp, p)

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errors.New("runtimetest: exec stream closed")
	}
	if s.stdinClosed {
		s.mu.Unlock()
		return errors.New("runtimetest: exec stdin closed")
	}
	if s.exited {
		s.mu.Unlock()
		return runtime.ErrSessionClosed
	}
	if s.strict {
		if s.entryIdx >= len(s.entries) || s.entries[s.entryIdx].Dir != "out" {
			err := fmt.Errorf("runtimetest: strict exec unexpected write at entry %d: %s", s.entryIdx, bytes.TrimSpace(cp))
			s.strictErrors = append(s.strictErrors, err)
			s.mu.Unlock()
			return err
		}
		want := s.entries[s.entryIdx].Line
		if !canonicalWriteEqual(cp, []byte(want), s.canonicalize) {
			err := fmt.Errorf("runtimetest: strict exec write mismatch at entry %d:\ngot:  %s\nwant: %s", s.entryIdx, bytes.TrimSpace(cp), want)
			s.strictErrors = append(s.strictErrors, err)
			s.mu.Unlock()
			return err
		}
	}
	s.writes = append(s.writes, cp)
	if s.entryIdx < len(s.entries) && s.entries[s.entryIdx].Dir == "out" {
		s.entryIdx++
		s.emitUntilBarrierLocked()
	}
	cb := s.onWrite
	s.mu.Unlock()

	if cb != nil {
		cb(cp, s)
	}
	return nil
}

// CloseStdin signals stdin EOF without killing the stream. Once all buffered
// stdout lines are read and no recording entries remain, ReadLine yields io.EOF.
func (s *ReplayExecStream) CloseStdin() error {
	s.mu.Lock()
	if !s.stdinClosed {
		s.stdinClosed = true
		s.broadcastLocked()
	}
	s.mu.Unlock()
	return nil
}

// ReadLine returns the next stdout line (without trailing \r\n), io.EOF once
// stdout terminates, or ctx.Err() if ctx is canceled while waiting.
func (s *ReplayExecStream) ReadLine(ctx context.Context) ([]byte, error) {
	for {
		s.mu.Lock()
		if len(s.stdoutQueue) > 0 {
			line := s.stdoutQueue[0]
			s.stdoutQueue = s.stdoutQueue[1:]
			s.mu.Unlock()
			cp := make([]byte, len(line))
			copy(cp, line)
			return cp, nil
		}
		if s.closed || s.exited || (s.stdinClosed && s.entryIdx >= len(s.entries)) {
			s.mu.Unlock()
			return nil, io.EOF
		}
		waitCh := s.notify
		s.mu.Unlock()

		select {
		case <-waitCh:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// Stderr returns a snapshot copy of stderr bytes emitted so far.
func (s *ReplayExecStream) Stderr() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.stderrBuf.Bytes()
	if len(b) == 0 {
		return nil
	}
	cp := make([]byte, len(b))
	copy(cp, b)
	return cp
}

// Close closes the stream and unblocks any pending ReadLine calls. Idempotent.
func (s *ReplayExecStream) Close() error {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.closeDone)
		s.broadcastLocked()
	}
	s.mu.Unlock()
	return nil
}

// PushStdoutLine appends a stdout line programmatically for dynamic tests.
func (s *ReplayExecStream) PushStdoutLine(line string) {
	s.mu.Lock()
	if !s.closed && !s.exited {
		s.stdoutQueue = append(s.stdoutQueue, []byte(line))
		s.broadcastLocked()
	}
	s.mu.Unlock()
}

// PushStderrLine appends a stderr line programmatically.
func (s *ReplayExecStream) PushStderrLine(line string) {
	s.mu.Lock()
	if !s.closed && !s.exited {
		s.stderrBuf.WriteString(line)
		s.stderrBuf.WriteByte('\n')
	}
	s.mu.Unlock()
}

// PushExit marks the stream exited so ReadLine returns io.EOF after draining
// queued stdout lines.
func (s *ReplayExecStream) PushExit() {
	s.mu.Lock()
	if !s.exited {
		s.exited = true
		s.broadcastLocked()
	}
	s.mu.Unlock()
}

// Writes returns a deep copy of all stdin writes recorded so far.
func (s *ReplayExecStream) Writes() [][]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([][]byte, len(s.writes))
	for i, w := range s.writes {
		cp := make([]byte, len(w))
		copy(cp, w)
		out[i] = cp
	}
	return out
}

// WriteLines returns recorded stdin writes as trimmed strings.
func (s *ReplayExecStream) WriteLines() []string {
	ws := s.Writes()
	out := make([]string, len(ws))
	for i, w := range ws {
		out[i] = string(bytes.TrimRight(w, "\r\n"))
	}
	return out
}

// ResetWrites clears recorded stdin writes.
func (s *ReplayExecStream) ResetWrites() {
	s.mu.Lock()
	s.writes = nil
	s.mu.Unlock()
}

// Closed reports whether Close was called (or triggered by ctx cancellation).
func (s *ReplayExecStream) Closed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

// StdinClosed reports whether CloseStdin was called.
func (s *ReplayExecStream) StdinClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stdinClosed
}

// bindContext closes the stream automatically when ctx is canceled, mirroring
// real Host.Exec process-group teardown on context cancellation.
func (s *ReplayExecStream) bindContext(ctx context.Context) {
	if ctx == nil || ctx.Done() == nil {
		return
	}
	go func() {
		select {
		case <-ctx.Done():
			_ = s.Close()
		case <-s.closeDone:
		}
	}()
}
