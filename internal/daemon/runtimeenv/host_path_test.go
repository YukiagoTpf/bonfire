package runtimeenv

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBuildEnvPrependsExecutableDir(t *testing.T) {
	self := filepath.Join("/home/me", "bin", "bonfire")
	dir := filepath.Dir(self)
	sep := string(os.PathListSeparator)

	h := NewDaemonHost(HostOptions{
		EnvID:   "runtime",
		HomeDir: t.TempDir(),
		Environ: func() []string { return []string{"PATH=/usr/bin" + sep + "/bin", "HERDR_PANE_ID=pane-1"} },
	})
	h.executable = func() (string, error) { return self, nil }

	got := h.buildEnv(nil, "s1", "tok")
	if got["PATH"] != dir+sep+"/usr/bin"+sep+"/bin" {
		t.Fatalf("PATH = %q, want the bonfire dir first", got["PATH"])
	}
	if _, ok := got["HERDR_PANE_ID"]; ok {
		t.Fatal("HERDR_PANE_ID leaked into the launch env")
	}

	again := h.buildEnv(nil, "s1", "tok")
	if again["PATH"] != got["PATH"] {
		t.Fatalf("prepending twice changed PATH: %q then %q", got["PATH"], again["PATH"])
	}

	overlay := h.buildEnv(map[string]string{"PATH": "/opt/custom"}, "", "")
	if overlay["PATH"] != dir+sep+"/opt/custom" {
		t.Fatalf("overlay PATH = %q, want %s first then /opt/custom", overlay["PATH"], dir)
	}

	empty := NewDaemonHost(HostOptions{
		Environ: func() []string { return nil },
	})
	empty.executable = func() (string, error) { return self, nil }
	bare := empty.buildEnv(nil, "", "")
	if bare["PATH"] != dir {
		t.Fatalf("empty PATH = %q, want just the bonfire dir", bare["PATH"])
	}
}

func TestBuildEnvPrependsWindowsPathKey(t *testing.T) {
	self := filepath.Join("/home/me", "bin", "bonfire")
	dir := filepath.Dir(self)
	h := NewDaemonHost(HostOptions{
		Environ: func() []string { return []string{`Path=C:\Windows`} },
	})
	h.executable = func() (string, error) { return self, nil }
	got := h.buildEnv(nil, "", "")
	if _, ok := got["PATH"]; ok {
		t.Fatal("wrote PATH as well as Path, leaving two path keys")
	}
	want := dir + string(os.PathListSeparator) + `C:\Windows`
	if got["Path"] != want {
		t.Fatalf("Path = %q, want %q", got["Path"], want)
	}
}
