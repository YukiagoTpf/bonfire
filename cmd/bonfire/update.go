package main

import (
	"errors"
	"fmt"

	"github.com/YukiagoTpf/bonfire/internal/daemon"
)

// updateCmd has the daemon update to the hub's newest build now, instead
// of at its next check (docs/architecture.md §14.2).
func updateCmd(args []string) error {
	if len(args) > 0 {
		return errors.New("usage: bonfire update")
	}
	home, err := daemon.Home()
	if err != nil {
		return err
	}
	fmt.Println("Asking the hub for a newer bonfire…")
	resp, err := daemon.Update(daemon.SocketPath(home))
	if err != nil {
		return err
	}
	if resp.Error != "" {
		return errors.New(resp.Error)
	}
	fmt.Println(resp.Message)
	return nil
}
