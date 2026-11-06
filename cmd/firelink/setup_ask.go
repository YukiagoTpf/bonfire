package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"golang.org/x/term"
)

// asker asks setup's questions on the terminal. With -y it asks nothing
// and takes the defaults; a question with no default is an error then,
// naming the flag that answers it.
type asker struct {
	in  *bufio.Reader // nil: no terminal
	out io.Writer
	yes bool
	// secret reads a line without echoing it; nil reads it from in.
	secret func() (string, error)
	// restore puts the terminal back as it was, echo included.
	restore func()
}

// terminalAsker asks on stdin when it is a terminal and on /dev/tty
// otherwise: under `curl … | sh` stdin is the script.
func terminalAsker(out io.Writer, yes bool) *asker {
	a := &asker{out: out, yes: yes}
	if yes {
		return a
	}
	f := os.Stdin
	if !term.IsTerminal(int(f.Fd())) {
		tty, err := os.Open("/dev/tty")
		if err != nil {
			return a
		}
		f = tty
	}
	a.in = bufio.NewReader(f)
	if fd := int(f.Fd()); term.IsTerminal(fd) {
		if st, err := term.GetState(fd); err == nil {
			a.restore = func() { term.Restore(fd, st) }
		}
		a.secret = func() (string, error) {
			b, err := term.ReadPassword(fd)
			fmt.Fprintln(a.out)
			return string(b), err
		}
	}
	return a
}

var errNoTerminal = errors.New("no terminal to ask on; run with -y and the flags for the answers (firelink setup -h)")

func (a *asker) line() (string, error) {
	if a.in == nil {
		return "", errNoTerminal
	}
	s, err := a.in.ReadString('\n')
	if err != nil && (s == "" || !errors.Is(err, io.EOF)) {
		if errors.Is(err, io.EOF) {
			return "", errors.New("no answer: the input ended")
		}
		return "", err
	}
	return strings.TrimSpace(s), nil
}

// text asks for a line; empty takes def. flag names the flag that answers
// it, for the error under -y with no default.
func (a *asker) text(q, def, flag string) (string, error) {
	if a.yes {
		if def == "" {
			return "", fmt.Errorf("-y: give %s", flag)
		}
		return def, nil
	}
	for {
		if def != "" {
			fmt.Fprintf(a.out, "%s [%s]: ", q, def)
		} else {
			fmt.Fprintf(a.out, "%s: ", q)
		}
		s, err := a.line()
		if err != nil {
			return "", err
		}
		if s == "" {
			s = def
		}
		if s != "" {
			return s, nil
		}
	}
}

// confirm asks yes or no.
func (a *asker) confirm(q string, def bool) (bool, error) {
	if a.yes {
		return def, nil
	}
	hint := "y/N"
	if def {
		hint = "Y/n"
	}
	for {
		fmt.Fprintf(a.out, "%s [%s]: ", q, hint)
		s, err := a.line()
		if err != nil {
			return false, err
		}
		switch strings.ToLower(s) {
		case "":
			return def, nil
		case "y", "yes":
			return true, nil
		case "n", "no":
			return false, nil
		}
	}
}

// choose asks for one of the options by number; def is an index.
func (a *asker) choose(q string, opts []string, def int) (int, error) {
	if a.yes {
		return def, nil
	}
	fmt.Fprintln(a.out, q)
	for i, o := range opts {
		fmt.Fprintf(a.out, "  %d) %s\n", i+1, o)
	}
	for {
		fmt.Fprintf(a.out, "Choose [%d]: ", def+1)
		s, err := a.line()
		if err != nil {
			return 0, err
		}
		if s == "" {
			return def, nil
		}
		if n, err := strconv.Atoi(s); err == nil && n >= 1 && n <= len(opts) {
			return n - 1, nil
		}
	}
}

// password asks for a secret without echoing it.
func (a *asker) password(q, flag string) (string, error) {
	if a.yes {
		return "", fmt.Errorf("-y: give %s", flag)
	}
	if a.in == nil {
		return "", errNoTerminal
	}
	fmt.Fprintf(a.out, "%s (not shown): ", q)
	if a.secret != nil {
		s, err := a.secret()
		return strings.TrimSpace(s), err
	}
	return a.line()
}
