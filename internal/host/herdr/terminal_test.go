package herdr

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"
)

// When FAKE_HERDR is set, the test binary acts as `herdr terminal session`.
func TestMain(m *testing.M) {
	if os.Getenv("FAKE_HERDR") == "1" {
		fakeHerdrTerminal(os.Args[1:])
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fakeHerdrTerminal(args []string) {
	if len(args) < 4 || args[0] != "terminal" || args[1] != "session" {
		fmt.Fprintln(os.Stderr, "bad args", args)
		os.Exit(2)
	}
	cols, rows := 80, 24
	for i := 4; i+1 < len(args); i++ {
		switch args[i] {
		case "--cols":
			cols, _ = strconv.Atoi(args[i+1])
		case "--rows":
			rows, _ = strconv.Atoi(args[i+1])
		}
	}
	seq := 0
	frame := func(full bool, b []byte) {
		seq++
		out, _ := json.Marshal(map[string]any{"type": "terminal.frame", "seq": seq, "encoding": "ansi",
			"width": cols, "height": rows, "full": full, "bytes": base64.StdEncoding.EncodeToString(b)})
		fmt.Println(string(out))
	}
	frame(true, []byte("\x1b[2J"+args[3]))
	if args[2] == "observe" {
		time.Sleep(time.Minute)
		return
	}
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		var m struct {
			Type       string `json:"type"`
			Bytes      string `json:"bytes"`
			Cols, Rows int
			Direction  string `json:"direction"`
		}
		json.Unmarshal(sc.Bytes(), &m)
		switch m.Type {
		case "terminal.input":
			b, _ := base64.StdEncoding.DecodeString(m.Bytes)
			frame(false, b)
		case "terminal.resize":
			cols, rows = m.Cols, m.Rows
			frame(true, []byte("resized"))
		case "terminal.scroll":
			frame(false, []byte(m.Direction))
		case "terminal.release":
			fmt.Println(`{"type":"terminal.closed","reason":"detached"}`)
			return
		}
	}
}

func next(t *testing.T, term *Terminal) TerminalMessage {
	t.Helper()
	select {
	case m, ok := <-term.Messages():
		if !ok {
			t.Fatal("stream ended")
		}
		return m
	case <-time.After(5 * time.Second):
		t.Fatal("no message")
	}
	return TerminalMessage{}
}

func TestTerminalObserve(t *testing.T) {
	t.Setenv("FAKE_HERDR", "1")
	term, err := StartTerminal(context.Background(), TerminalOptions{Binary: os.Args[0], Target: "w1:p1", Cols: 90, Rows: 30})
	if err != nil {
		t.Fatal(err)
	}
	m := next(t, term)
	if m.Type != "terminal.frame" || !m.Full || m.Width != 90 || m.Height != 30 || string(m.Bytes) != "\x1b[2Jw1:p1" {
		t.Fatalf("frame %+v", m)
	}
	if err := term.Input([]byte("x")); err == nil {
		t.Fatal("an observer took input")
	}
	term.Close()
	select {
	case <-term.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("not stopped")
	}
}

func TestTerminalControl(t *testing.T) {
	t.Setenv("FAKE_HERDR", "1")
	term, err := StartTerminal(context.Background(), TerminalOptions{Binary: os.Args[0], Target: "w1:p1", Cols: 80, Rows: 24, Control: true, Takeover: true})
	if err != nil {
		t.Fatal(err)
	}
	next(t, term)
	term.Input([]byte("ls\r"))
	if m := next(t, term); string(m.Bytes) != "ls\r" || m.Full {
		t.Fatalf("echo %+v", m)
	}
	term.Resize(70, 20)
	if m := next(t, term); m.Width != 70 || m.Height != 20 || !m.Full {
		t.Fatalf("resize %+v", m)
	}
	term.Scroll(-3)
	if m := next(t, term); string(m.Bytes) != "up" {
		t.Fatalf("scroll %+v", m)
	}
	go term.Release()
	if m := next(t, term); m.Type != "terminal.closed" || m.Reason != "detached" {
		t.Fatalf("closed %+v", m)
	}
	select {
	case <-term.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("not stopped")
	}
}

type blockedTerminalWriter struct {
	started chan struct{}
	closed  chan struct{}
}

func (w *blockedTerminalWriter) Write([]byte) (int, error) {
	close(w.started)
	<-w.closed
	return 0, io.ErrClosedPipe
}

func (w *blockedTerminalWriter) Close() error {
	close(w.closed)
	return nil
}

func TestTerminalCloseUnblocksPipeWrite(t *testing.T) {
	pipe := &blockedTerminalWriter{started: make(chan struct{}), closed: make(chan struct{})}
	term := &Terminal{cmd: &exec.Cmd{}, stdin: pipe}
	res := make(chan error, 1)
	go func() { res <- term.Input([]byte("blocked")) }()
	<-pipe.started
	go term.Close()
	select {
	case err := <-res:
		if err != io.ErrClosedPipe {
			t.Fatalf("blocked write returned %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Close did not unblock the write")
	}
}
