//go:build !unix

package main

import (
	"errors"
	"os/exec"
)

// runAsUser: the hub runs on Linux only.
func runAsUser(cmd *exec.Cmd, name string) error {
	return errors.New("firelink update is for the hub's Linux server")
}
