// Package protocol defines the local wire protocol between bonfire and a
// bonfire-holder process.
package protocol

import "time"

const (
	// Version is the local wire protocol version.
	Version = 1
	// HolderVersion is the holder implementation version. Running holders keep
	// this version until their agent exits; new daemon builds must remain able to
	// attach to supported older versions.
	HolderVersion = "1.0.0"
)

type Greeting struct {
	Type            string `json:"type"`
	ProtocolVersion int    `json:"protocol_version"`
	HolderVersion   string `json:"holder_version"`
	HolderID        string `json:"holder_id"`
	PID             int    `json:"pid"`
	OldestSeq       uint64 `json:"oldest_seq"`
	NewestSeq       uint64 `json:"newest_seq"`
}

type ClientMessage struct {
	Type            string `json:"type"`
	ProtocolVersion int    `json:"protocol_version,omitempty"`
	LastSeq         uint64 `json:"last_seq,omitempty"`
	Seq             uint64 `json:"seq,omitempty"`
	Data            []byte `json:"data,omitempty"`
	Force           bool   `json:"force,omitempty"`
	GraceMillis     int64  `json:"grace_ms,omitempty"`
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
