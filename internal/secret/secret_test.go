package secret

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "credentials.json")
	want := []byte(`{"token":"t0k3n"}`)
	if err := WriteFile(path, want); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if sealed := bytes.HasPrefix(raw, prefix); sealed != (runtime.GOOS == "windows") {
		t.Errorf("sealed=%v on %s: %q", sealed, runtime.GOOS, raw)
	}
	got, err := ReadFile(path)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("got %q, %v", got, err)
	}
	if runtime.GOOS != "windows" {
		if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
			t.Errorf("mode %v", st.Mode())
		}
	}
}

func TestPlainFilesStillLoad(t *testing.T) {
	got, err := Open([]byte(`{"token":"plain"}`))
	if err != nil || string(got) != `{"token":"plain"}` {
		t.Fatalf("got %q, %v", got, err)
	}
}
