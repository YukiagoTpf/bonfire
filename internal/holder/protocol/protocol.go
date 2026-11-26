// Package protocol defines the local wire protocol between bonfire and a
// bonfire-holder process.
package protocol

import "time"

const (
	// Version is the local wire protocol major version. Peers with the same
	// major version remain compatible across holder binary upgrades.
	Version = 1
	// HolderVersion is reported for diagnostics and selecting the binary used by
	// new sessions. It is not an attachment compatibility gate.
	HolderVersion = "1.0.0"
)

func Compatible(version int) bool { return version == Version }

func SupportedCapabilities() []string {
	return []string{"ack", "input", "input_result", "close_stdin", "terminate"}
}

func HasCapability(capabilities []string, capability string) bool {
	for _, candidate := range capabilities {
		if candidate == capability {
			return true
		}
	}
	return false
}

type Greeting struct {
	Type            string   `json:"type"`
	ProtocolVersion int      `json:"protocol_version"`
	HolderVersion   string   `json:"holder_version"`
	HolderID        string   `json:"holder_id"`
	PID             int      `json:"pid"`
	OldestSeq       uint64   `json:"oldest_seq"`
	NewestSeq       uint64   `json:"newest_seq"`
	Capabilities    []string `json:"capabilities"`
}

// ClientMessage is what a client sends. The Data of an "input" is whole
// messages for the agent, never part of one (runtime.Transport.Write): the
// holder takes it or refuses it (input_queue_overflow, stdin_closed) as a
// whole, and a refusal leaves later inputs to be taken as usual.
type ClientMessage struct {
	Type            string   `json:"type"`
	ProtocolVersion int      `json:"protocol_version,omitempty"`
	LastSeq         uint64   `json:"last_seq,omitempty"`
	Seq             uint64   `json:"seq,omitempty"`
	Data            []byte   `json:"data,omitempty"`
	Force           bool     `json:"force,omitempty"`
	GraceMillis     int64    `json:"grace_ms,omitempty"`
	WriteID         uint64   `json:"write_id,omitempty"`
	Capabilities    []string `json:"capabilities,omitempty"`
}

type WriteAccepted struct {
	Type    string `json:"type"`
	WriteID uint64 `json:"write_id"`
}

// HolderError is the holder's own error, apart from the agent's output. It
// answers an input the holder refused (WriteID is that input's), or comes
// on its own: an accepted input that could not be written to the agent's
// stdin (WriteID is that input's when it came over the same connection,
// else 0), a refused close_stdin, a message the holder does not know.
// Those that come on their own reach the attached client, or the next one
// when none is attached or its connection ends before they are written. A
// client without input_result gets them as stderr records instead, while
// the agent runs: nothing follows the exit record.
type HolderError struct {
	Type    string `json:"type"`
	Kind    string `json:"kind"`
	WriteID uint64 `json:"write_id,omitempty"`
	Message string `json:"message"`
}

// HolderError kinds.
const (
	// Answers to an input.
	ErrorInputQueueOverflow = "input_queue_overflow"
	ErrorStdinClosed        = "stdin_closed"
	// On their own.
	ErrorStdinWriteFailed   = "stdin_write_failed"
	ErrorCloseStdinRejected = "close_stdin_rejected"
	ErrorUnsupportedMessage = "unsupported_message"
)

// AnswersInput reports whether a HolderError of this kind is the answer
// to its input. Only those finish a client's Write; the holder queues an
// input's write_accepted before any error of another kind about it.
func AnswersInput(kind string) bool {
	return kind == ErrorInputQueueOverflow || kind == ErrorStdinClosed
}

type Record struct {
	Type   string    `json:"type"`
	Seq    uint64    `json:"seq"`
	Stream string    `json:"stream"`
	Data   []byte    `json:"data,omitempty"`
	At     time.Time `json:"at"`
}

type ExitPayload struct {
	Code  int    `json:"code"`
	Error string `json:"error,omitempty"`
}
