package runtimeenv

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// While a hand-back waits for its entry's send to settle, no checkpoint
// past it is saved (nor acked): a crash then replays the hand-back. Once
// it is handled the pending checkpoint goes out.
func TestJ9HeldHandBackHoldsTheCheckpoint(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "runtime")
	env, err := New(Config{HomeDir: t.TempDir(), StateDir: stateDir})
	if err != nil {
		t.Fatal(err)
	}
	s := &rtSession{
		key: "s_j9", id: "claude:j9-1", ref: runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "j9-1"},
		holderID: "h-j9", cwd: "/tmp",
		lastCheckpoint: &runtime.RunnerState{Version: 1, Ref: runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "j9-1"}, HolderID: "h-j9", LastSeq: 7},
		pendingPersist: true,
		settling:       map[string]*runtime.QueueEvent{"qa": {ClientMsgID: "qa", State: runtime.QueueDiscarded}},
	}
	env.flushPendingCheckpoint(s, nil, true)
	if _, err := os.Stat(sessionRecordPath(stateDir, s.key)); err == nil {
		t.Fatal("a checkpoint past a held hand-back was saved")
	}
	s.settling["qa"] = nil // settling, nothing held
	env.flushPendingCheckpoint(s, nil, true)
	if _, err := os.Stat(sessionRecordPath(stateDir, s.key)); err != nil {
		t.Fatalf("the pending checkpoint did not go out once nothing was held: %v", err)
	}
}

// An attachment with no blob (a transcript's image on the computer) is not
// offered to the App.
func TestJ9AttachmentsWithoutBlobLeftOut(t *testing.T) {
	got := toProtoAttachments([]runtime.Attachment{{Name: "shot.png", Path: "/home/me/shot.png"}, {BlobID: "b1", Name: "a.png"}})
	if len(got) != 1 || got[0].GetBlobId() != "b1" {
		t.Fatalf("attachments %v", got)
	}
	if toProtoAttachments([]runtime.Attachment{{Path: "/home/me/x.png"}}) != nil {
		t.Fatal("only blobless attachments still listed")
	}
}
