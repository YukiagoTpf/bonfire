package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"

	"golang.org/x/term"

	"github.com/YukiagoTpf/bonfire/internal/client"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// detachKey ends `bonfire term` (Ctrl-], as in telnet).
const detachKey = 0x1d

// termCmd shows a session's terminal; with -control it also drives it at
// this terminal's size until Ctrl-].
func termCmd(ctx context.Context, c *client.Client, f *client.Fleet, args []string) error {
	fs := flag.NewFlagSet("term", flag.ContinueOnError)
	control := fs.Bool("control", false, "take control at this terminal's size")
	force := fs.Bool("force", false, "take the pane from a program on the computer")
	pos, err := parseArgs(fs, args)
	if err != nil || len(pos) != 1 {
		return errors.New("usage: bonfire term <session> [-control] [-force]")
	}
	ref, err := sessionArg(f, pos[0])
	if err != nil {
		return err
	}
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return errors.New("bonfire term needs a terminal")
	}
	ts := &pb.TerminalSubscribe{Force: *force}
	if *control {
		cols, rows, err := term.GetSize(fd)
		if err != nil {
			return err
		}
		ts.Control = &pb.TerminalSize{Cols: uint32(cols), Rows: uint32(rows)}
	}
	old, err := term.MakeRaw(fd)
	if err != nil {
		return err
	}
	fmt.Print("\x1b[?1049h\x1b[H\x1b[2J")
	var reason string
	defer func() {
		fmt.Print("\x1b[0m\x1b[?25h\x1b[?1049l")
		term.Restore(fd, old)
		if reason != "" {
			fmt.Fprintln(os.Stderr, reason)
		}
	}()

	topic := "terminal/" + ref.MachineId + "/" + ref.EnvId + "/" + ref.SessionId
	if _, err := call(ctx, c, &pb.Envelope{Body: &pb.Envelope_Subscribe{Subscribe: &pb.Subscribe{Topic: topic, Terminal: ts}}}); err != nil {
		return err
	}
	input := make(chan []byte)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := os.Stdin.Read(buf)
			if err != nil {
				close(input)
				return
			}
			input <- append([]byte(nil), buf[:n]...)
		}
	}()
	winch := notifyResize()
	driving := *control
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-c.Done():
			reason = "connection closed"
			return nil
		case b, ok := <-input:
			if !ok {
				return nil
			}
			if i := indexByte(b, detachKey); i >= 0 {
				if driving && i > 0 {
					c.Notify(ctx, &pb.Envelope{Body: &pb.Envelope_TerminalInput{TerminalInput: &pb.TerminalInput{Session: ref, Data: b[:i]}}})
				}
				if driving {
					c.Notify(ctx, &pb.Envelope{Body: &pb.Envelope_TerminalRelease{TerminalRelease: &pb.TerminalRelease{Session: ref}}})
				}
				return nil
			}
			if driving {
				c.Notify(ctx, &pb.Envelope{Body: &pb.Envelope_TerminalInput{TerminalInput: &pb.TerminalInput{Session: ref, Data: b}}})
			}
		case <-winch:
			if cols, rows, err := term.GetSize(fd); err == nil && driving {
				c.Notify(ctx, &pb.Envelope{Body: &pb.Envelope_TerminalResize{TerminalResize: &pb.TerminalResize{Session: ref, Size: &pb.TerminalSize{Cols: uint32(cols), Rows: uint32(rows)}}}})
			}
		case ev := <-c.Events():
			if fr := ev.GetTerminalFrame(); fr != nil && client.Key(fr.Session) == client.Key(ref) {
				os.Stdout.Write(fr.Data)
			}
			if st := ev.GetTerminalState(); st != nil && client.Key(st.Session) == client.Key(ref) {
				switch st.Mode {
				case pb.TerminalMode_TERMINAL_MODE_CONTROL:
					driving = true
				case pb.TerminalMode_TERMINAL_MODE_BUSY:
					reason = "a program on the computer holds the terminal; use -force to take it"
					return nil
				case pb.TerminalMode_TERMINAL_MODE_TAKEN:
					reason = "taken over by " + st.Reason
					return nil
				case pb.TerminalMode_TERMINAL_MODE_ENDED:
					reason = "terminal ended: " + st.Reason
					return nil
				case pb.TerminalMode_TERMINAL_MODE_UNSUPPORTED:
					reason = "this machine has no terminal streams"
					return nil
				default:
					driving = false
				}
			}
		}
	}
}

func indexByte(b []byte, c byte) int {
	for i, x := range b {
		if x == c {
			return i
		}
	}
	return -1
}
