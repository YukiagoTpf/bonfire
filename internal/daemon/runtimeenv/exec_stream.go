package runtimeenv

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"sync"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/sysproc"
)

const maxExecStderrBytes = 1 << 20

type execLineResult struct {
	line []byte
	err  error
}

type execProcessController interface {
	KillGroup() error
	Close() error
}

// osExecStream implements runtime.ExecStream for short-lived bidirectional child
// processes started by DaemonHost.Exec without a holder.
type osExecStream struct {
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	stdout   io.ReadCloser
	stderr   io.ReadCloser
	procCtrl execProcessController

	writeMu     sync.Mutex
	stdinClosed bool

	stderrMu  sync.Mutex
	stderrBuf bytes.Buffer

	lines      chan execLineResult
	readerDone chan struct{}
	stderrDone chan struct{}
	waitDone   chan struct{}
	closeDone  chan struct{}
	closeOnce  sync.Once
}

func startOSExecStream(ctx context.Context, spec runtime.LaunchSpec, mergedEnv map[string]string) (*osExecStream, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(spec.Argv) == 0 {
		return nil, errors.New("runtimeenv: Exec requires non-empty argv")
	}

	cmd := exec.Command(spec.Argv[0], spec.Argv[1:]...)
	sysproc.HideWindow(cmd)
	configureExecProcess(cmd)
	if spec.Cwd != "" {
		cmd.Dir = spec.Cwd
	}
	cmd.Env = mapToEnviron(mergedEnv)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		_ = stderr.Close()
		return nil, err
	}
	ctrl, err := attachExecProcess(cmd)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = stdin.Close()
		_ = stdout.Close()
		_ = stderr.Close()
		_ = cmd.Wait()
		return nil, err
	}

	s := &osExecStream{
		cmd:        cmd,
		stdin:      stdin,
		stdout:     stdout,
		stderr:     stderr,
		procCtrl:   ctrl,
		lines:      make(chan execLineResult, 64),
		readerDone: make(chan struct{}),
		stderrDone: make(chan struct{}),
		waitDone:   make(chan struct{}),
		closeDone:  make(chan struct{}),
	}

	go s.drainStderr()
	go s.readStdoutLines()
	go func() {
		defer close(s.waitDone)
		<-s.readerDone
		<-s.stderrDone
		_ = s.cmd.Wait()
		if s.procCtrl != nil {
			_ = s.procCtrl.Close()
		}
	}()

	if ctx.Done() != nil {
		go func() {
			select {
			case <-ctx.Done():
				_ = s.Close()
			case <-s.closeDone:
			}
		}()
	}

	return s, nil
}

func (s *osExecStream) drainStderr() {
	defer close(s.stderrDone)
	buf := make([]byte, 16<<10)
	for {
		n, err := s.stderr.Read(buf)
		if n > 0 {
			s.stderrMu.Lock()
			if s.stderrBuf.Len() < maxExecStderrBytes {
				remain := maxExecStderrBytes - s.stderrBuf.Len()
				if n > remain {
					s.stderrBuf.Write(buf[:remain])
				} else {
					s.stderrBuf.Write(buf[:n])
				}
			}
			s.stderrMu.Unlock()
		}
		if err != nil {
			return
		}
	}
}

func (s *osExecStream) readStdoutLines() {
	defer close(s.readerDone)
	defer close(s.lines)
	br := bufio.NewReaderSize(s.stdout, 64<<10)
	for {
		b, err := br.ReadBytes('\n')
		if len(b) > 0 {
			trimmed := bytes.TrimRight(b, "\r\n")
			cp := make([]byte, len(trimmed))
			copy(cp, trimmed)
			select {
			case s.lines <- execLineResult{line: cp}:
			case <-s.closeDone:
				return
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				select {
				case s.lines <- execLineResult{err: err}:
				case <-s.closeDone:
				}
			}
			return
		}
	}
}

func (s *osExecStream) Write(ctx context.Context, p []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.stdinClosed {
		return errors.New("runtimeenv: exec stdin closed")
	}
	_, err := s.stdin.Write(p)
	return err
}

func (s *osExecStream) CloseStdin() error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.stdinClosed {
		return nil
	}
	s.stdinClosed = true
	return s.stdin.Close()
}

func (s *osExecStream) ReadLine(ctx context.Context) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case res, ok := <-s.lines:
		if !ok {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return nil, io.EOF
		}
		if res.err != nil {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return nil, res.err
		}
		return res.line, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *osExecStream) Stderr() []byte {
	s.stderrMu.Lock()
	defer s.stderrMu.Unlock()
	b := s.stderrBuf.Bytes()
	if len(b) == 0 {
		return nil
	}
	cp := make([]byte, len(b))
	copy(cp, b)
	return cp
}

func (s *osExecStream) Close() error {
	s.closeOnce.Do(func() {
		close(s.closeDone)
		_ = s.CloseStdin()
		if s.procCtrl != nil {
			_ = s.procCtrl.KillGroup()
		} else if s.cmd.Process != nil {
			_ = s.cmd.Process.Kill()
		}
	})
	<-s.waitDone
	return nil
}

var _ runtime.ExecStream = (*osExecStream)(nil)
