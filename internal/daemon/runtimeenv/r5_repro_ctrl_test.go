package runtimeenv_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

var _ = os.ReadFile
var _ = json.Marshal

func TestR5ControlNonLegacyRebootRestore(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	holders := newFakeHolderManager()
	piAd := newFakeAdapter(runtime.KindPi)
	piAd.caps.ForkFromTurn = true
	piAd.caps.RewindConversation = true
	ref, h := r4PiSessionWithTurns(t, stateDir, tmp, holders, piAd, []string{"t1", "t2", "t3"})

	tl, _ := filepath.Glob(filepath.Join(stateDir, "sessions", "*.turns.jsonl"))
	if len(tl) != 1 {
		t.Fatalf("want 1 turns.jsonl, got %d", len(tl))
	}
	var raw map[string]any
	recPath, _ := filepath.Glob(filepath.Join(stateDir, "sessions", "*[^l].json"))
	b, _ := os.ReadFile(recPath[0])
	_ = json.Unmarshal(b, &raw)
	raw["turns"] = []map[string]string{{"turn_id": "t1", "prompt": "prompt t1"}, {"turn_id": "t2", "prompt": "prompt t2"}, {"turn_id": "t3", "prompt": "prompt t3"}}
	b, _ = json.Marshal(raw)
	_ = recPath
	_ = b
	_ = holders.Cleanup(ctx, h.holderID) // the holder vanished (reboot)

	env2, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{piAd}})
	_ = env2.Start(ctx)
	env2.Shutdown(ctx)

	env3, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{piAd}})
	_ = env3.Start(ctx)
	defer env3.Shutdown(ctx)
	if _, err := env3.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: "wake"}}}); err != nil {
		t.Fatalf("wake: %v", err)
	}
	err := r4RewindDry(t, env3, ref, "t2")
	t.Logf("Rewind(t2) after reboot-restore of a legacy record and one more restart: %v", err)
	if err != nil {
		t.Errorf("legacy embedded turns lost on the reboot/sleeping restore path: %v", err)
	}
}
