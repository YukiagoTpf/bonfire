package codex

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
)

func TestIdentifyVisibleRequiresCodexThreadIDFooter(t *testing.T) {
	const id = "00000000-0000-7000-8000-000000000001"
	fixture, err := os.ReadFile("testdata/screens/thread_id.ansi.txt")
	if err != nil {
		t.Fatal(err)
	}
	ad := &Adapter{Home: t.TempDir()}
	pane := &herdr.Pane{Agent: "codex", Cwd: "/home/me/project", TerminalTitle: id}
	info := &herdr.ProcessInfo{Foreground: []herdr.Process{{PID: os.Getpid(), Name: "codex"}}}
	configure := func(item string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(ad.Home, "config.toml"), []byte("[tui]\nstatus_line = [\""+item+"\"]\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	configure("thread-title")
	if got := ad.IdentifyVisible(pane, info, string(fixture)); got != nil {
		t.Fatalf("thread title mistaken for ID: %+v", got)
	}
	configure("thread-id")
	if got := ad.IdentifyVisible(pane, info, string(fixture)); got == nil || !got.PaneVerified || got.SessionID != id {
		t.Fatalf("footer evidence = %+v", got)
	}
	for _, bad := range []string{
		"",
		"  " + id,
		strings.ReplaceAll(string(fixture), id, id[:29]+"..."),
		strings.ReplaceAll(string(fixture), id, "Session: "+id),
		strings.ReplaceAll(string(fixture), "›", "·"),
	} {
		if got := ad.IdentifyVisible(pane, info, bad); got != nil {
			t.Fatalf("accepted a non-footer screen: %+v", got)
		}
	}
	pane.Scroll = &herdr.Scroll{OffsetFromBottom: 1}
	if got := ad.IdentifyVisible(pane, info, string(fixture)); got != nil {
		t.Fatalf("accepted a scrolled viewport: %+v", got)
	}
	if got := ad.IdentifyVisible(pane, &herdr.ProcessInfo{}, string(fixture)); got != nil {
		t.Fatalf("accepted a pane without a foreground Codex process: %+v", got)
	}
}
