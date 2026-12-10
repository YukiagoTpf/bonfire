package codex

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

func TestPaneIdentityConfigCache(t *testing.T) {
	ad := &Adapter{Home: t.TempDir()}
	path := filepath.Join(ad.Home, "config.toml")
	write := func(item string, when time.Time) {
		t.Helper()
		if err := os.WriteFile(path, []byte("[tui]\nstatus_line = [\""+item+"\"]\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}
	}
	first := time.Unix(1700000000, 0)
	write("thread-id", first)
	if !ad.PaneIdentityConfigured() || !ad.PaneIdentityConfigured() {
		t.Fatal("initial footer config was not enabled")
	}
	write("thread-title", first.Add(time.Second))
	if ad.PaneIdentityConfigured() {
		t.Fatal("cache retained a config after its timestamp changed")
	}
	write("thread-id", first.Add(time.Second))
	if !ad.PaneIdentityConfigured() {
		t.Fatal("cache retained a config after its size changed")
	}
	write("session-id", first.Add(time.Second))
	if ad.PaneIdentityConfigured() {
		t.Fatal("session-id enabled thread footer verification")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if ad.PaneIdentityConfigured() {
		t.Fatal("removed config still enabled the footer")
	}
}

func TestUnshadedApprovalParserIsOptIn(t *testing.T) {
	data, err := os.ReadFile("testdata/screens/thread_id_approval.ansi.txt")
	if err != nil {
		t.Fatal(err)
	}
	ad := &Adapter{Home: t.TempDir()}
	if got := ad.ParseScreen(string(data)).Dialog; got != nil {
		t.Fatalf("default parser behavior changed: %+v", got)
	}
	if err := os.WriteFile(filepath.Join(ad.Home, "config.toml"), []byte("[tui]\nstatus_line = [\"thread-id\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ad.ParseScreen(string(data)).Dialog; got == nil || got.Approval == nil {
		t.Fatalf("footer parser did not recognize approval: %+v", got)
	}
}
