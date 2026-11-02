package agent

// AsyncQuestions is implemented by agents that ask questions without
// stopping their work (Codex's request_user_input_async): a question waits
// in the transcript until a message in the agent's own format answers it
// (docs/protocol.md §7.3).
type AsyncQuestions interface {
	// WatchQuestions follows a transcript for the questions still waiting.
	WatchQuestions(path string) QuestionWatch
	// AnswerMessage is the message that answers questions, by question id.
	// It is one line: it may be typed while the agent works.
	AnswerMessage(qs []AsyncQuestion, answers map[string]string) string
}

// QuestionWatch reads what a transcript gained since the last call and
// returns the questions still waiting, in the order they were asked.
type QuestionWatch interface {
	Waiting() ([]AsyncQuestion, error)
}

// AsyncQuestion is one question an agent asked without stopping.
type AsyncQuestion struct {
	// The agent's id for the question.
	ID string
	// Questions asked together share it.
	Group   string
	Title   string
	Options []string
}
