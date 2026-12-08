package agent

import (
	"context"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/screen"
)

// PermissionDenial is implemented by an agent that accepts a reason in
// its own command approval dialog.
type PermissionDenial interface {
	// After confirming the denial, returns any reason still to be sent as a message.
	DenyWithReason(ctx context.Context, d TypingDriver, dialog *screen.Dialog, reason string) (nextMessage string, err error)
}

// QuestionForms is implemented by agents whose question tool, when no hook
// takes it, waits on screen as a form of several questions shown one at a
// time (Claude's AskUserQuestion, docs/protocol.md §7.4): the transcript has
// the whole call, so one card asks every question, and keys answer them.
type QuestionForms interface {
	// WatchForms follows a transcript for question calls still waiting.
	WatchForms(transcript string) FormWatch
	// AnswerForm answers the form on screen, a question at a time, then
	// submits it if qs are all its questions. It reads the screen after
	// every key and stops at anything unexpected (ErrNotConfirmed, or
	// screen.ErrTyping when someone types into the form), never cancelling
	// the form. ErrNoSuchOption: an answer does not fit its question.
	AnswerForm(ctx context.Context, d TypingDriver, qs *pb.Questions, answers []*pb.Answer) error
}

// FormWatch reads what a transcript gained since the last call.
type FormWatch interface {
	// Waiting returns the latest unanswered question in the current turn, or nil.
	Waiting() (*FormCall, error)
}

// FormCall is a question call waiting for its answers.
type FormCall struct {
	// The agent's id for the call (Claude's tool_use id).
	ID        string
	Questions *pb.Questions
}

// TypingDriver is a Driver that can also type words without Enter.
type TypingDriver interface {
	Driver
	Type(ctx context.Context, text string) error
}
