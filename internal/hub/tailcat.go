package hub

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"regexp"
	"syscall"
	"time"
)

// A link to a remote hub with no address this hub can reach (a hub in a
// private network) goes through tailcat (github.com/tailscale/tailcat,
// BSD-3-Clause): a user-space WireGuard tunnel that punches through NAT,
// with DERP relays when it cannot, and needs no account, root or TUN
// device. The remote side runs `tailcat serve <port>` next to its hub and
// gets an address, "tc…"; this hub runs `tailcat forward <address>
// 0:<port>` and dials the local port it gets. tailcat is a program of its
// own, run as one: none of its code is in firelink.
//
// The address is a secret: whoever has it reaches the remote hub's port.
// It is read from a file, never logged, and passed to tailcat on its
// command line, which other users of this machine can see.

// TailcatConfig reaches a remote hub through tailcat.
type TailcatConfig struct {
	// The tailcat program; "tailcat" in PATH by default.
	Bin string
	// Holds the remote side's tailcat address.
	AddressFile string
	// The port tailcat serves there: the remote hub's.
	Port int
}

// How long tailcat may take to open its local port.
const tailcatStartWait = time.Minute

// tailcatForward is a running `tailcat forward`.
type tailcatForward struct {
	// Where it listens, "127.0.0.1:<port>".
	addr string
	// Closed when it exits.
	done chan struct{}
	cmd  *exec.Cmd
}

var tailcatListening = regexp.MustCompile(`^# forwarding (\S+) -> remote`)

// startTailcat runs `tailcat forward` and waits for its local port.
func startTailcat(ctx context.Context, cfg TailcatConfig, log *slog.Logger) (*tailcatForward, error) {
	address, err := readTokenFile(cfg.AddressFile)
	if err != nil {
		return nil, fmt.Errorf("tailcat address: %w", err)
	}
	bin := cfg.Bin
	if bin == "" {
		bin = "tailcat"
	}
	port := cfg.Port
	if port <= 0 || port > 65535 {
		return nil, fmt.Errorf("tailcat: bad port %d", port)
	}
	cmd := exec.Command(bin, "forward", address, fmt.Sprintf("0:%d", port))
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("tailcat: %w", err)
	}
	fw := &tailcatForward{done: make(chan struct{}), cmd: cmd}
	found := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
			line := sc.Text()
			if m := tailcatListening.FindStringSubmatch(line); m != nil {
				select {
				case found <- m[1]:
				default:
				}
				continue
			}
			log.Debug("tailcat", "line", redactTailcat(line))
		}
	}()
	go func() {
		cmd.Wait()
		close(fw.done)
	}()
	select {
	case fw.addr = <-found:
		log.Info("tailcat tunnel up", "local", fw.addr)
		return fw, nil
	case <-fw.done:
		return nil, errors.New("tailcat ended before it listened")
	case <-ctx.Done():
		fw.stop()
		return nil, ctx.Err()
	case <-time.After(tailcatStartWait):
		fw.stop()
		return nil, errors.New("tailcat did not listen in time")
	}
}

// OpenTailcat runs a tailcat tunnel to a remote hub and returns its local
// address, for `firelink link add`, and how to close it.
func OpenTailcat(ctx context.Context, cfg TailcatConfig, log *slog.Logger) (string, func(), error) {
	fw, err := startTailcat(ctx, cfg, log)
	if err != nil {
		return "", nil, err
	}
	return fw.addr, fw.stop, nil
}

// stop ends tailcat: politely, then not.
func (fw *tailcatForward) stop() {
	if fw.cmd.Process == nil {
		return
	}
	fw.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-fw.done:
	case <-time.After(3 * time.Second):
		fw.cmd.Process.Kill()
		<-fw.done
	}
}

var tailcatAddress = regexp.MustCompile(`tc[A-Za-z0-9_-]{16,}`)

// redactTailcat hides tailcat addresses in a line for the logs.
func redactTailcat(s string) string {
	return tailcatAddress.ReplaceAllStringFunc(s, func(string) string { return "tc…" })
}
