//go:build windows

package herdr

import (
	"context"
	"net"

	"github.com/Microsoft/go-winio"
)

// On Windows herdr listens on a named pipe named after the socket path; the
// .sock file itself only marks the running server.
func dial(ctx context.Context, path string) (net.Conn, error) {
	return winio.DialPipeContext(ctx, PipeName(path))
}
