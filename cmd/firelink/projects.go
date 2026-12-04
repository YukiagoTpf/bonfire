package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

func projectsCmd(args []string) error {
	pos, configPath := flags(flag.NewFlagSet("projects", flag.ContinueOnError), args)
	if len(pos) != 1 || pos[0] != "unsplit" {
		return errors.New("usage: firelink projects unsplit")
	}
	cfg, err := loadConfig(*configPath)
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(cfg.DataDir, "hub.db")); err != nil {
		return err
	}
	lock, err := lockHub(cfg.DataDir)
	if err != nil {
		return err
	}
	defer lock.Close()
	s, err := openStore(cfg)
	if err != nil {
		return err
	}
	defer s.Close()
	if err := s.UnsplitProjects(); err != nil {
		return err
	}
	fmt.Println("Project folders restored.")
	return nil
}

// Leave the lock file in place. Closing it releases the OS lock, including
// after a crash; unlinking it would allow a second lock on a different inode.
func lockHub(dir string) (*os.File, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, ".firelink.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockHubFile(f); err != nil {
		f.Close()
		return nil, fmt.Errorf("cannot lock the hub data directory (stop firelink serve before unsplit): %w", err)
	}
	return f, nil
}
