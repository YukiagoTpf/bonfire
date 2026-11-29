package acp

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// A command past what the card keeps is judged on the whole of it: an
// rm -rf after 4 KB of padding still marks the card.
func TestPermissionJudgedOnWholeInput(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-danger")
	defer tr.Detach()
	cmd := "echo " + strings.Repeat("x", 2*maxToolOutputBytes) + " && rm -rf build"
	tr.PushStdoutLine(`{"jsonrpc":"2.0","id":90,"method":"session/request_permission","params":{"sessionId":"` + gsid + `","toolCall":{"toolCallId":"tc-big","kind":"execute","title":"Run","rawInput":{"command":"` + cmd + `"}},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"}]}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.InteractionOpenedEvent); return ok })
	op := evs[len(evs)-1].(runtime.InteractionOpenedEvent)
	if len(op.Permission.Input) >= len(cmd) {
		t.Fatalf("the card kept the whole input (%d bytes); the test needs it cut", len(op.Permission.Input))
	}
	if !op.Permission.Destructive || !strings.Contains(op.Permission.DestructiveReason, "rm -rf build") {
		t.Fatalf("card %+v", op.Permission)
	}
}
