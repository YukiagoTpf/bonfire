package runtimeenv_test

import (
	"path/filepath"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/repogit"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

type folderUplink struct{ *recordingUplink }

func (folderUplink) MachineID() string { return "machine" }

func TestRuntimeRunningAndEndedFolders(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	dir := t.TempDir()
	if _, err := repogit.Run(t.Context(), dir, "init", "-b", "topic"); err != nil {
		t.Fatal(err)
	}
	up := folderUplink{newRecordingUplink()}
	e := startLedgerEnv(t, runtimeenv.Config{HomeDir: t.TempDir(), Holders: newFakeHolderManager(),
		Adapters: []runtime.Adapter{newFakeAdapter(runtime.KindClaude)}}, nil)
	if err := e.Attach(t.Context(), up, nil); err != nil {
		t.Fatal(err)
	}
	s := startLedgerSession(t, e, &pb.StartSession{Launcher: "claude", Cwd: dir})
	read := func(source, agent string) {
		t.Helper()
		reply, err := e.HandleRequest(t.Context(), &pb.Envelope{Body: &pb.Envelope_BrowseFolders{BrowseFolders: &pb.BrowseFolders{EnvId: e.ID()}}})
		got := reply.GetFolderList().GetFolders()
		if err != nil || len(got) != 1 || got[0].Path != dir || got[0].Source != source || got[0].Agent != agent || got[0].UsedAtMs <= 0 || got[0].Branch != "topic" {
			t.Fatalf("%s: %v, %v", source, got, err)
		}
	}
	read("running", "claude")
	reply, err := e.HandleRequest(t.Context(), &pb.Envelope{Body: &pb.Envelope_CheckFolder{CheckFolder: &pb.CheckFolder{EnvId: e.ID(), Dir: dir}}})
	if err != nil || reply.GetFolderCheck().GetRepoKey() != "local:machine:"+filepath.Clean(dir) {
		t.Fatalf("runtime checkout identity: %v, %v", reply, err)
	}
	if _, err := e.HandleRequest(t.Context(), &pb.Envelope{Body: &pb.Envelope_EndSession{EndSession: &pb.EndSession{Session: s.Ref, Force: true}}}); err != nil {
		t.Fatal(err)
	}
	up.waitFor(t, "ended session removed from report", func(events []*pb.Envelope) bool {
		sawSession := false
		for _, ev := range events {
			if rep := ev.GetSessionsReport(); rep != nil {
				if len(rep.Sessions) == 0 && sawSession {
					return true
				}
				sawSession = len(rep.Sessions) > 0
			}
		}
		return false
	})
	read("recent", "")
}
