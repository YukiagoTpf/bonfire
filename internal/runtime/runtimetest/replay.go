// Package runtimetest provides deterministic test doubles, fixture replay,
// sanitization checks, and the 13-item contract test suite for runtime.Adapter
// implementations without spawning real agent processes.
package runtimetest

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"sync"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// RecordingEntry is one line from a recorded agent session fixture:
// {"t":<ms>,"dir":"out"|"in"|"err","line":"..."}.
//   - "out": client -> agent stdin (acts as a replay barrier)
//   - "in":  agent -> client stdout
//   - "err": agent -> client stderr
type RecordingEntry struct {
	T    int64  `json:"t"`
	Dir  string `json:"dir"`
	Line string `json:"line"`
}

// ParseRecording parses a JSONL recording stream into entries.
func ParseRecording(r io.Reader) ([]RecordingEntry, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	var out []RecordingEntry
	lineNo := 0
	for sc.Scan() {
		lineNo++
		raw := bytes.TrimSpace(sc.Bytes())
		if len(raw) == 0 {
			continue
		}
		var e RecordingEntry
		if err := json.Unmarshal(raw, &e); err != nil {
			return nil, fmt.Errorf("recording line %d: %w", lineNo, err)
		}
		if e.Dir != "out" && e.Dir != "in" && e.Dir != "err" {
			return nil, fmt.Errorf("recording line %d: invalid dir %q", lineNo, e.Dir)
		}
		out = append(out, e)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// LoadRecording reads and parses a JSONL recording file from disk.
func LoadRecording(path string) ([]RecordingEntry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ParseRecording(f)
}

// replayLog is the holder-side state shared across Detach / ResumeFrom cycles.
type replayLog struct {
	mu            sync.Mutex
	entries       []RecordingEntry
	entryIdx      int
	frames        []runtime.Frame
	nextSeq       uint64
	writes        [][]byte
	stdinClosed   bool
	exited        bool
	terminated    bool
	forceTerm     bool
	ackedSeq      uint64
	ackCalls      []uint64
	maxFrameBytes int
	holderVersion string
	baseTime      time.Time
	strict        bool
	canonicalize  func(any) any
	strictErrors  []error
	failNextWrite error
	writeResult   func(p []byte) (deliver bool, err error)
	onWrite       func(p []byte, rt *ReplayTransport)
	notify        chan struct{}
}

func newReplayLog(entries []RecordingEntry, maxFrameBytes int) *replayLog {
	l := &replayLog{
		entries:       append([]RecordingEntry(nil), entries...),
		nextSeq:       1,
		maxFrameBytes: maxFrameBytes,
		holderVersion: "runtimetest-1",
		baseTime:      time.Unix(1_700_000_000, 0).UTC(),
		notify:        make(chan struct{}),
	}
	l.emitUntilBarrierLocked()
	return l
}

func (l *replayLog) broadcastLocked() {
	close(l.notify)
	l.notify = make(chan struct{})
}

func (l *replayLog) appendFrameLocked(stream runtime.StreamID, at time.Time, data []byte) uint64 {
	if l.exited {
		return l.nextSeq - 1
	}
	if stream != runtime.StreamExit && l.maxFrameBytes > 0 && len(data) > l.maxFrameBytes {
		var lastSeq uint64
		for off := 0; off < len(data); off += l.maxFrameBytes {
			end := min(off+l.maxFrameBytes, len(data))
			lastSeq = l.appendSingleFrameLocked(stream, at, data[off:end])
		}
		return lastSeq
	}
	return l.appendSingleFrameLocked(stream, at, data)
}

func (l *replayLog) appendSingleFrameLocked(stream runtime.StreamID, at time.Time, data []byte) uint64 {
	seq := l.nextSeq
	l.nextSeq++
	cp := make([]byte, len(data))
	copy(cp, data)
	l.frames = append(l.frames, runtime.Frame{
		Seq:    seq,
		Stream: stream,
		At:     at,
		Data:   cp,
	})
	if stream == runtime.StreamExit {
		l.exited = true
	}
	l.broadcastLocked()
	return seq
}

// emitUntilBarrierLocked emits all leading "in"/"err" entries until the next "out" barrier.
func (l *replayLog) emitUntilBarrierLocked() {
	for l.entryIdx < len(l.entries) {
		e := l.entries[l.entryIdx]
		if e.Dir == "out" {
			return
		}
		l.entryIdx++
		at := l.baseTime.Add(time.Duration(e.T) * time.Millisecond)
		line := []byte(e.Line + "\n")
		switch e.Dir {
		case "in":
			l.appendFrameLocked(runtime.StreamStdout, at, line)
		case "err":
			l.appendFrameLocked(runtime.StreamStderr, at, line)
		}
	}
}

// ReplayTransport implements runtime.Transport backed by a JSONL recording and/or
// programmatic frame pushes. It supports Detach() + ResumeFrom(lastSeq) to test
// daemon restart recovery accurately.
type ReplayTransport struct {
	log    *replayLog
	frames chan runtime.Frame

	mu       sync.Mutex
	detached bool
	stop     chan struct{}
	done     chan struct{}
}

// NewReplayTransport constructs a ReplayTransport starting at seq 1 with optional
// preloaded JSONL recording entries.
func NewReplayTransport(entries ...RecordingEntry) *ReplayTransport {
	return attachReplayLog(newReplayLog(entries, 0), 0)
}

// NewChunkedReplayTransport constructs a ReplayTransport whose stdout/stderr
// payloads are split into consecutive frames of at most maxFrameBytes bytes
// (cutting across arbitrary byte boundaries, including mid-line / mid-JSON).
func NewChunkedReplayTransport(maxFrameBytes int, entries ...RecordingEntry) *ReplayTransport {
	return attachReplayLog(newReplayLog(entries, maxFrameBytes), 0)
}

// NewManualTransport constructs a ReplayTransport with no recording entries for
// programmatic PushStdout / PushStderr / PushExit control.
func NewManualTransport() *ReplayTransport {
	return NewReplayTransport()
}

// SetMaxFrameBytes splits all subsequent stdout/stderr frames into chunks of
// at most n bytes (0 disables splitting). Existing frames are untouched.
func (rt *ReplayTransport) SetMaxFrameBytes(n int) {
	rt.log.mu.Lock()
	rt.log.maxFrameBytes = n
	rt.log.mu.Unlock()
}

func attachReplayLog(log *replayLog, afterSeq uint64) *ReplayTransport {
	rt := &ReplayTransport{
		log:    log,
		frames: make(chan runtime.Frame, 256),
		stop:   make(chan struct{}),
		done:   make(chan struct{}),
	}
	go rt.pump(afterSeq)
	return rt
}

func (rt *ReplayTransport) pump(afterSeq uint64) {
	defer close(rt.done)
	defer close(rt.frames)

	cursor := 0
	// Advance cursor to the first frame with Seq > afterSeq.
	rt.log.mu.Lock()
	for cursor < len(rt.log.frames) && rt.log.frames[cursor].Seq <= afterSeq {
		cursor++
	}
	rt.log.mu.Unlock()

	for {
		rt.log.mu.Lock()
		for cursor < len(rt.log.frames) && rt.log.frames[cursor].Seq <= afterSeq {
			cursor++
		}
		if cursor < len(rt.log.frames) {
			f := rt.log.frames[cursor]
			cursor++
			rt.log.mu.Unlock()
			select {
			case rt.frames <- f:
			case <-rt.stop:
				return
			}
			continue
		}
		if rt.log.exited {
			rt.log.mu.Unlock()
			return
		}
		waitCh := rt.log.notify
		rt.log.mu.Unlock()

		select {
		case <-waitCh:
		case <-rt.stop:
			return
		}
	}
}

// SetOnWrite registers an optional callback invoked after each Write call.
func (rt *ReplayTransport) SetOnWrite(fn func(p []byte, rt *ReplayTransport)) {
	rt.log.mu.Lock()
	rt.log.onWrite = fn
	rt.log.mu.Unlock()
}

// SetHolderVersion overrides the string returned by HolderVersion().
func (rt *ReplayTransport) SetHolderVersion(v string) {
	rt.log.mu.Lock()
	rt.log.holderVersion = v
	rt.log.mu.Unlock()
}

// SetStrict enables or disables strict write verification against recorded "out"
// entries. When enabled, each Write must match the next recorded "out" entry
// (canonical JSON equality when both parse as JSON, trimmed string equality
// otherwise) and unexpected extra writes return an error. Every mismatch is also
// recorded in StrictErrors() so callers and RunContractSuite catch violations
// even if an adapter ignores a Write error.
func (rt *ReplayTransport) SetStrict(on bool) {
	rt.log.mu.Lock()
	rt.log.strict = on
	rt.log.mu.Unlock()
}

// SetCanonicalize registers an optional JSON normalizer applied to both the
// actual and expected decoded JSON values in strict mode (for stripping or
// normalizing random fields like uuid or request_id before comparison).
func (rt *ReplayTransport) SetCanonicalize(fn func(any) any) {
	rt.log.mu.Lock()
	rt.log.canonicalize = fn
	rt.log.mu.Unlock()
}

// StrictErrors returns a copy of all strict-mode mismatches recorded on this
// transport log.
func (rt *ReplayTransport) StrictErrors() []error {
	rt.log.mu.Lock()
	defer rt.log.mu.Unlock()
	out := make([]error, len(rt.log.strictErrors))
	copy(out, rt.log.strictErrors)
	return out
}

func canonicalWriteEqual(got, want []byte, canonicalize func(any) any) bool {
	g := bytes.TrimSpace(got)
	w := bytes.TrimSpace(want)
	var gj, wj any
	if json.Unmarshal(g, &gj) == nil && json.Unmarshal(w, &wj) == nil {
		if canonicalize != nil {
			gj = canonicalize(gj)
			wj = canonicalize(wj)
		}
		return reflect.DeepEqual(gj, wj)
	}
	return bytes.Equal(g, w)
}

// FailNextWrite injects a one-shot error returned by the very next Write call
// without recording the write, triggering strict mode, or advancing any barrier.
func (rt *ReplayTransport) FailNextWrite(err error) {
	rt.log.mu.Lock()
	rt.log.failNextWrite = err
	rt.log.mu.Unlock()
}

// SetWriteResult decides each later Write's outcome the way a holder can: fn
// says whether the bytes reach the agent (recorded, onWrite called) and which
// error Write returns. A Write that is delivered and still fails models one the
// holder took while the caller's ctx ended, or whose answer lay behind output;
// one not delivered models a refusal. nil restores plain Writes.
//
//   - fn runs under the transport's lock: it must not call the transport.
//   - FailNextWrite comes first: a Write it fails never reaches fn.
//   - The setting belongs to the recording, so a ResumeFrom transport keeps it.
//   - In strict mode a delivered Write is still checked against the recording;
//     a mismatch returns the strict error instead of fn's.
func (rt *ReplayTransport) SetWriteResult(fn func(p []byte) (deliver bool, err error)) {
	rt.log.mu.Lock()
	rt.log.writeResult = fn
	rt.log.mu.Unlock()
}

// Write records bytes written by the Runner and advances the recording past the
// next "out" barrier (if any).
func (rt *ReplayTransport) Write(ctx context.Context, p []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	rt.mu.Lock()
	detached := rt.detached
	rt.mu.Unlock()
	if detached {
		return errors.New("runtimetest: transport detached")
	}

	cp := make([]byte, len(p))
	copy(cp, p)

	rt.log.mu.Lock()
	if rt.log.stdinClosed {
		rt.log.mu.Unlock()
		return errors.New("runtimetest: stdin closed")
	}
	if rt.log.exited {
		rt.log.mu.Unlock()
		return runtime.ErrSessionClosed
	}
	if rt.log.failNextWrite != nil {
		err := rt.log.failNextWrite
		rt.log.failNextWrite = nil
		rt.log.mu.Unlock()
		return err
	}
	var resultErr error
	if fn := rt.log.writeResult; fn != nil {
		deliver, err := fn(cp)
		if !deliver {
			rt.log.mu.Unlock()
			return err
		}
		resultErr = err
	}
	if rt.log.strict {
		if rt.log.entryIdx >= len(rt.log.entries) || rt.log.entries[rt.log.entryIdx].Dir != "out" {
			err := fmt.Errorf("runtimetest: strict mode unexpected write at entry %d: %s", rt.log.entryIdx, bytes.TrimSpace(cp))
			rt.log.strictErrors = append(rt.log.strictErrors, err)
			rt.log.mu.Unlock()
			return err
		}
		want := rt.log.entries[rt.log.entryIdx].Line
		if !canonicalWriteEqual(cp, []byte(want), rt.log.canonicalize) {
			err := fmt.Errorf("runtimetest: strict write mismatch at entry %d:\ngot:  %s\nwant: %s", rt.log.entryIdx, bytes.TrimSpace(cp), want)
			rt.log.strictErrors = append(rt.log.strictErrors, err)
			rt.log.mu.Unlock()
			return err
		}
	}
	rt.log.writes = append(rt.log.writes, cp)
	if rt.log.entryIdx < len(rt.log.entries) && rt.log.entries[rt.log.entryIdx].Dir == "out" {
		rt.log.entryIdx++
		rt.log.emitUntilBarrierLocked()
	}
	cb := rt.log.onWrite
	rt.log.mu.Unlock()

	if cb != nil {
		cb(cp, rt)
	}
	return resultErr
}

// CloseStdin marks stdin closed. Detach never calls CloseStdin.
func (rt *ReplayTransport) CloseStdin() error {
	rt.log.mu.Lock()
	rt.log.stdinClosed = true
	rt.log.mu.Unlock()
	return nil
}

// Frames returns the sequenced frame channel for this transport attachment.
func (rt *ReplayTransport) Frames() <-chan runtime.Frame { return rt.frames }

// Ack records the acknowledgement call and updates the highest acknowledged seq.
// Adapters MUST NOT call Ack (owned exclusively by RuntimeEnv); RunContractSuite
// asserts AckCalls() is empty for every adapter.
func (rt *ReplayTransport) Ack(seq uint64) error {
	rt.log.mu.Lock()
	rt.log.ackCalls = append(rt.log.ackCalls, seq)
	if seq > rt.log.ackedSeq {
		rt.log.ackedSeq = seq
	}
	rt.log.mu.Unlock()
	return nil
}

// HolderVersion returns the simulated holder version.
func (rt *ReplayTransport) HolderVersion() string {
	rt.log.mu.Lock()
	defer rt.log.mu.Unlock()
	return rt.log.holderVersion
}

// Detach closes this transport consumer WITHOUT closing stdin or terminating the
// simulated agent process.
func (rt *ReplayTransport) Detach() error {
	rt.mu.Lock()
	if !rt.detached {
		rt.detached = true
		close(rt.stop)
	}
	rt.mu.Unlock()
	<-rt.done
	return nil
}

// Terminate stops the simulated agent process and delivers StreamExit.
func (rt *ReplayTransport) Terminate(_ context.Context, force bool) error {
	rt.log.mu.Lock()
	rt.log.terminated = true
	if force {
		rt.log.forceTerm = true
	}
	alreadyExited := rt.log.exited
	if !alreadyExited {
		code := 0
		errMsg := ""
		if force {
			code = -1
			errMsg = "killed"
		}
		payload, _ := json.Marshal(runtime.ExitPayload{ExitCode: code, Error: errMsg})
		rt.log.appendFrameLocked(runtime.StreamExit, time.Now().UTC(), payload)
	}
	rt.log.mu.Unlock()
	return nil
}

// PushStdout appends a raw stdout frame (a trailing newline is added if absent when
// calling PushStdoutLine).
func (rt *ReplayTransport) PushStdout(data []byte) uint64 {
	rt.log.mu.Lock()
	defer rt.log.mu.Unlock()
	return rt.log.appendFrameLocked(runtime.StreamStdout, time.Now().UTC(), data)
}

// PushStdoutLine appends one JSON/text line to stdout with a trailing newline.
func (rt *ReplayTransport) PushStdoutLine(line string) uint64 {
	return rt.PushStdout([]byte(line + "\n"))
}

// PushStderr appends a raw stderr frame.
func (rt *ReplayTransport) PushStderr(data []byte) uint64 {
	rt.log.mu.Lock()
	defer rt.log.mu.Unlock()
	return rt.log.appendFrameLocked(runtime.StreamStderr, time.Now().UTC(), data)
}

// PushExit appends the final StreamExit frame and ends the stream.
func (rt *ReplayTransport) PushExit(exitCode int, errMsg string) uint64 {
	payload, _ := json.Marshal(runtime.ExitPayload{ExitCode: exitCode, Error: errMsg})
	rt.log.mu.Lock()
	defer rt.log.mu.Unlock()
	return rt.log.appendFrameLocked(runtime.StreamExit, time.Now().UTC(), payload)
}

// ResumeFrom returns a fresh ReplayTransport attached to the same underlying holder
// log, delivering all frames with Seq > lastSeq (modeling daemon restart Attach).
func (rt *ReplayTransport) ResumeFrom(lastSeq uint64) *ReplayTransport {
	return attachReplayLog(rt.log, lastSeq)
}

// Writes returns a deep copy of all byte slices written to stdin since creation
// or the last ResetWrites call.
func (rt *ReplayTransport) Writes() [][]byte {
	rt.log.mu.Lock()
	defer rt.log.mu.Unlock()
	out := make([][]byte, len(rt.log.writes))
	for i, w := range rt.log.writes {
		cp := make([]byte, len(w))
		copy(cp, w)
		out[i] = cp
	}
	return out
}

// WriteLines returns recorded writes as trimmed strings.
func (rt *ReplayTransport) WriteLines() []string {
	ws := rt.Writes()
	out := make([]string, len(ws))
	for i, w := range ws {
		out[i] = string(bytes.TrimRight(w, "\r\n"))
	}
	return out
}

// ResetWrites clears the recorded stdin writes (useful before negative capability checks).
func (rt *ReplayTransport) ResetWrites() {
	rt.log.mu.Lock()
	rt.log.writes = nil
	rt.log.mu.Unlock()
}

// StdinClosed reports whether CloseStdin was called.
func (rt *ReplayTransport) StdinClosed() bool {
	rt.log.mu.Lock()
	defer rt.log.mu.Unlock()
	return rt.log.stdinClosed
}

// Detached reports whether Detach was called on this attachment.
func (rt *ReplayTransport) Detached() bool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.detached
}

// Terminated reports whether Terminate was called and whether force was set.
func (rt *ReplayTransport) Terminated() (terminated, force bool) {
	rt.log.mu.Lock()
	defer rt.log.mu.Unlock()
	return rt.log.terminated, rt.log.forceTerm
}

// AckedSeq returns the highest acknowledged sequence number.
func (rt *ReplayTransport) AckedSeq() uint64 {
	rt.log.mu.Lock()
	defer rt.log.mu.Unlock()
	return rt.log.ackedSeq
}

// AckCalls returns a copy of every sequence number passed to Ack in call order.
func (rt *ReplayTransport) AckCalls() []uint64 {
	rt.log.mu.Lock()
	defer rt.log.mu.Unlock()
	out := make([]uint64, len(rt.log.ackCalls))
	copy(out, rt.log.ackCalls)
	return out
}

// snapshotFrames returns a copy of all emitted frames in this replay log.
func (rt *ReplayTransport) snapshotFrames() []runtime.Frame {
	rt.log.mu.Lock()
	defer rt.log.mu.Unlock()
	out := make([]runtime.Frame, len(rt.log.frames))
	for i, f := range rt.log.frames {
		cp := make([]byte, len(f.Data))
		copy(cp, f.Data)
		f.Data = cp
		out[i] = f
	}
	return out
}

// LastSeq returns the highest emitted frame sequence number (0 if none).
func (rt *ReplayTransport) LastSeq() uint64 {
	rt.log.mu.Lock()
	defer rt.log.mu.Unlock()
	return rt.log.nextSeq - 1
}
