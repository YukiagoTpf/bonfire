package protocol

import "slices"

// Capabilities announced in the handshake (docs/protocol.md §2.3). A side
// sends the messages of a capability only when the other side announced it.
const (
	// Terminal streams (§9): TerminalOpen and the messages that follow.
	CapTerminal = "terminal"
)

// HasCap reports whether a capability list contains c.
func HasCap(caps []string, c string) bool { return slices.Contains(caps, c) }
