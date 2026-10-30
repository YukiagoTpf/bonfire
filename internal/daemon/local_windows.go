//go:build windows

package daemon

import (
	"context"
	"net"
	"os/user"

	"github.com/Microsoft/go-winio"
)

// listenLocal opens a named pipe that only the current user can open.
func listenLocal(path string) (net.Listener, error) {
	u, err := user.Current()
	if err != nil {
		return nil, err
	}
	// Owner and the current user's SID: full access; nobody else.
	sddl := "D:P(A;;GA;;;" + u.Uid + ")"
	return winio.ListenPipe(pipeName(path), &winio.PipeConfig{SecurityDescriptor: sddl})
}

func dialLocal(ctx context.Context, path string) (net.Conn, error) {
	return winio.DialPipeContext(ctx, pipeName(path))
}

func pipeName(path string) string { return `\\.\pipe\` + path }
