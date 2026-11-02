package main

import (
	"debug/pe"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/YukiagoTpf/bonfire/internal/dist"
)

func TestGUICopy(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a Windows binary")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "main.go")
	os.WriteFile(src, []byte("package main\nfunc main() {}\n"), 0o644)
	exe := filepath.Join(dir, "hello.exe")
	cmd := exec.Command("go", "build", "-o", exe, src)
	cmd.Env = append(os.Environ(), "GOOS=windows", "GOARCH=amd64", "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("cannot build for Windows: %v: %s", err, out)
	}
	gui := filepath.Join(dir, "hellow.exe")
	if err := writeGUICopy(exe, gui); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]uint16{exe: pe.IMAGE_SUBSYSTEM_WINDOWS_CUI, gui: pe.IMAGE_SUBSYSTEM_WINDOWS_GUI} {
		f, err := pe.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		got := f.OptionalHeader.(*pe.OptionalHeader64).Subsystem
		f.Close()
		if got != want {
			t.Errorf("%s: subsystem %d, want %d", filepath.Base(path), got, want)
		}
	}
	if err := dist.SetGUISubsystem([]byte("#!/bin/sh\n")); err == nil {
		t.Error("patched a script")
	}
}

func TestTaskXML(t *testing.T) {
	x := taskXML(`MY-PC\me`, `C:\Users\me\.bonfire\bin\bonfirew.exe`, `C:\Users\me\.bonfire\daemon.log`, `C:\Users\me\.bonfire`)
	for _, want := range []string{
		`<UserId>MY-PC\me</UserId>`,
		`<RunLevel>LeastPrivilege</RunLevel>`,
		`<ExecutionTimeLimit>PT0S</ExecutionTimeLimit>`,
		`<Arguments>daemon -log "C:\Users\me\.bonfire\daemon.log"</Arguments>`,
	} {
		if !strings.Contains(x, want) {
			t.Errorf("missing %s", want)
		}
	}
	b := utf16File("<a>é</a>")
	if b[0] != 0xFF || b[1] != 0xFE {
		t.Fatal("no byte order mark")
	}
	u := make([]uint16, (len(b)-2)/2)
	for i := range u {
		u[i] = uint16(b[2+2*i]) | uint16(b[3+2*i])<<8
	}
	if string(utf16.Decode(u)) != "<a>é</a>" {
		t.Errorf("decoded %q", string(utf16.Decode(u)))
	}
}
