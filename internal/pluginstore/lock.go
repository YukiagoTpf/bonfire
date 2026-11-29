package pluginstore

import (
	"os"
	"path/filepath"
)

func (s *Store) lock() (func(), error) {
	if err := os.MkdirAll(s.Home, 0o700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(s.Home, ".plugins.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(file); err != nil {
		_ = file.Close()
		return nil, err
	}
	return func() { _ = file.Close() }, nil
}
