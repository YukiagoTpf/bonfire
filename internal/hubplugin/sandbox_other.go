//go:build !linux

package hubplugin

import "errors"

func prepareSandbox(_, _, _, _ string) ([]string, error) {
	return nil, errors.New("hub plugins require Linux Landlock")
}

func SandboxExec([]string) error { return errors.New("hub plugins require Linux Landlock") }
