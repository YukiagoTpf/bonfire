package protocol

import (
	"errors"
	"fmt"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Error codes, see docs/protocol.md §10.
const (
	CodeUnauthenticated = "unauthenticated"
	CodeForbidden       = "forbidden"
	CodeUnsupported     = "unsupported"
	CodeNotFound        = "not_found"
	CodeEnvOffline      = "env_offline"
	CodeHostUnavailable = "host_unavailable"
	CodeAlreadyResolved = "already_resolved"
	CodePromptChanged   = "prompt_changed"
	CodeExpired         = "expired"
	CodeRefused         = "refused"
	CodeAttachBusy      = "attach_busy"
	CodeTooLarge        = "too_large"
	CodeRateLimited     = "rate_limited"
	CodeInvalid         = "invalid"
	CodeInternal        = "internal"
	// CodeDisconnected is local only: the connection dropped before a reply.
	CodeDisconnected = "disconnected"
)

// NoActiveTurnMessage accompanies CodeInvalid on the wire. Legacy runtimes
// have no separate refusal reason for an already idle runner.
const NoActiveTurnMessage = "当前没有正在进行的对话"

// Error is a protocol error, sent to or received from the peer.
type Error struct {
	Msg *pb.Error
}

func (e *Error) Error() string {
	if e.Msg.GetMessage() == "" {
		return e.Msg.GetCode()
	}
	return e.Msg.GetCode() + ": " + e.Msg.GetMessage()
}

// Code returns the error's code.
func (e *Error) Code() string { return e.Msg.GetCode() }

// UnconfirmedSend explains an unknown delivery to command-line callers.
// Team sends receive this text through the daemon's local socket.
func UnconfirmedSend(reason pb.Refusal) string {
	switch reason {
	case pb.Refusal_REFUSAL_NOT_SUBMITTED:
		return "the message is still in the agent's input box. Check the terminal before resending"
	case pb.Refusal_REFUSAL_NOT_CONFIRMED:
		return "delivery could not be confirmed. Check the conversation or terminal before resending"
	default:
		return "the message may have gone through. Check the terminal"
	}
}

// Errorf builds a protocol error with the given code.
func Errorf(code, format string, args ...any) *Error {
	return &Error{Msg: &pb.Error{Code: code, Message: fmt.Sprintf(format, args...)}}
}

// CodeOf returns the protocol error code of err, or "" if err is not one.
func CodeOf(err error) string {
	var pe *Error
	if errors.As(err, &pe) {
		return pe.Code()
	}
	return ""
}

// toWire converts any error into a wire error. Errors that are not protocol
// errors become "internal" without leaking their text.
func toWire(err error) *pb.Error {
	var pe *Error
	if errors.As(err, &pe) {
		return pe.Msg
	}
	return &pb.Error{Code: CodeInternal, Message: "internal error"}
}
