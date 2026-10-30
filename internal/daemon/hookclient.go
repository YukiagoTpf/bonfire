package daemon

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"time"
)

const (
	// A hook that lost the daemon mid-wait keeps trying this long, with the
	// same attempt id, so a restarted daemon picks the card up again.
	hookResumeFor   = 2 * time.Minute
	hookResumeEvery = time.Second
)

// RunHook is `bonfire hook --agent A --event E`: forward the agent's hook
// input to the daemon, print the answer, return the exit code. Any failure
// means "no answer", so the agent asks in its own terminal.
func RunHook(socketPath, agentKind, event string, stdin io.Reader, stdout io.Writer) int {
	input, err := io.ReadAll(stdin)
	if err != nil || !json.Valid(input) {
		return 0
	}
	attempt := make([]byte, 8)
	rand.Read(attempt)
	req := HookRequest{
		Kind: "hook", Agent: agentKind, Event: event,
		Launch: os.Getenv("BONFIRE_LAUNCH"), Pane: os.Getenv("HERDR_PANE_ID"),
		Attempt: hex.EncodeToString(attempt), Input: input,
	}

	deadline := time.Time{}
	for {
		resp, connected, err := askDaemon(socketPath, &req)
		if err == nil && !resp.Retry {
			if len(resp.Output) > 0 {
				stdout.Write(resp.Output)
				stdout.Write([]byte("\n"))
			}
			return resp.ExitCode
		}
		// Never connected: no daemon, answer right away.
		if !connected && !req.Resume {
			return 0
		}
		if deadline.IsZero() {
			deadline = time.Now().Add(hookResumeFor)
		}
		if time.Now().After(deadline) {
			return 0
		}
		req.Resume = true
		time.Sleep(hookResumeEvery)
	}
}

func askDaemon(socketPath string, req *HookRequest) (resp HookResponse, connected bool, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	c, err := dialLocal(ctx, socketPath)
	cancel()
	if err != nil {
		return resp, false, err
	}
	defer c.Close()
	if err := writeJSON(c, req); err != nil {
		return resp, true, err
	}
	line, err := bufio.NewReader(c).ReadBytes('\n')
	if err != nil {
		return resp, true, err
	}
	err = json.Unmarshal(line, &resp)
	return resp, true, err
}
