// Package secret protects files that hold tokens. On Windows they are
// encrypted for the current user with DPAPI; elsewhere the file mode
// (0600) is the protection and the bytes are stored as they are
// (docs/architecture.md §13.2).
package secret

import (
	"bytes"
	"os"
	"path/filepath"
)

// prefix marks a sealed file; anything else is read as plain text, so
// files written by hand or by older versions still load.
var prefix = []byte("dpapi:")

// Open returns the plain bytes of a file's content.
func Open(b []byte) ([]byte, error) {
	if !bytes.HasPrefix(b, prefix) {
		return b, nil
	}
	return unseal(bytes.TrimSpace(b[len(prefix):]))
}

// WriteFile seals b and replaces path with it, readable only by the user.
func WriteFile(path string, b []byte) error {
	sealed, err := seal(b)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, sealed, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ReadFile reads and opens path.
func ReadFile(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Open(b)
}
