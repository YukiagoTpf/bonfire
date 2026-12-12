package main

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/YukiagoTpf/bonfire/internal/daemon"
)

// shareCmd adds session attachments (docs/features.md §4.4). An agent runs
// it in its session: each file is put where the hub can fetch it, and the line
// printed for it goes into the agent's transcript, where the daemon finds
// it and shows the file in the conversation.
func shareCmd(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: bonfire share <file>...")
	}
	home, err := daemon.Home()
	if err != nil {
		return err
	}
	for _, p := range args {
		abs, err := filepath.Abs(p)
		if err != nil {
			return err
		}
		a, err := daemon.ShareFile(home, abs)
		if err != nil {
			return err
		}
		fmt.Println(daemon.ShareLine(a))
	}
	return nil
}
