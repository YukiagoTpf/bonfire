package runtimeenv

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/sysproc"
)

const (
	maxExecStderrBytes = 1 << 20
	// execCloseWaitDelay bounds how long Exec.Close and RunOnce wait for
	// stdout/stderr pipes to reach EOF after the child process group is killed
	// (e.g. if an escaped setsid grandchild kept a pipe descriptor open).
	execCloseWaitDelay = 500 * time.Millisecond
)

type execLineResult struct {
	line []byte
	err  error
}

type execProcessController interface {
	KillGroup() error
	// BeforeReap runs once the child exits and before it is reaped: the
	// last moment its pid still names its process group for sure.
	BeforeReap()
	Close() error
}

// osExecStream implements runtime.ExecStream for short-lived bidirectional child
// processes started by DaemonHost.Exec without a holder.
type osExecStream struct {
	cmd      *exec.Cmd
	stdin    *os.File
	stdout   *os.File
	stderr   *os.File
	procCtrl execProcessController

	writeMu        sync.Mutex
	stdinClosed    atomic.Bool
	stdinCloseOnce sync.Once

	pipeCloseOnce sync.Once

	stderrMu  sync.Mutex
	stderrBuf bytes.Buffer

	lines      chan execLineResult
	readerDone chan struct{}
	stderrDone chan struct{}
	cmdDone    chan struct{}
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

	stdinR, stdinW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		_ = stdinR.Close()
		_ = stdinW.Close()
		return nil, err
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		_ = stdinR.Close()
		_ = stdinW.Close()
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		return nil, err
	}
	closeAllPipes := func() {
		_ = stdinR.Close()
		_ = stdinW.Close()
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		_ = stderrR.Close()
		_ = stderrW.Close()
	}

	cmd := exec.Command(spec.Argv[0], spec.Argv[1:]...)
	sysproc.HideWindow(cmd)
	configureExecProcess(cmd)
	if spec.Cwd != "" {
		cmd.Dir = spec.Cwd
	}
	cmd.Env = mapToEnviron(mergedEnv)
	cmd.Stdin = stdinR
	cmd.Stdout = stdoutW
	cmd.Stderr = stderrW

	if err := cmd.Start(); err != nil {
		closeAllPipes()
		return nil, err
	}
	// Close child-side pipe ends in parent immediately so EOF reflects child exit.
	_ = stdinR.Close()
	_ = stdoutW.Close()
	_ = stderrW.Close()

	ctrl, err := attachExecProcess(cmd)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = stdinW.Close()
		_ = stdoutR.Close()
		_ = stderrR.Close()
		_ = cmd.Wait()
		return nil, err
	}

	s := &osExecStream{
		cmd:        cmd,
		stdin:      stdinW,
		stdout:     stdoutR,
		stderr:     stderrR,
		procCtrl:   ctrl,
		lines:      make(chan execLineResult, 64),
		readerDone: make(chan struct{}),
		stderrDone: make(chan struct{}),
		cmdDone:    make(chan struct{}),
		waitDone:   make(chan struct{}),
		closeDone:  make(chan struct{}),
	}

	go s.drainStderr()
	go s.readStdoutLines()
	go func() {
		defer close(s.cmdDone)
		if s.procCtrl != nil {
			s.procCtrl.BeforeReap()
		}
		_ = s.cmd.Wait()
		// Reaped: the pid may be handed out again, so no signal may go to
		// it or its group from now on (R6 low 3).
		if s.procCtrl != nil {
			_ = s.procCtrl.Close()
		}
	}()
	go func() {
		defer close(s.waitDone)
		<-s.cmdDone
		// Give pipe readers a bounded window to drain remaining output; if an
		// escaped grandchild keeps stdout/stderr open, force-close read ends.
		select {
		case <-s.allPipesDone():
		case <-time.After(execCloseWaitDelay):
			s.closeReadPipes()
			<-s.readerDone
			<-s.stderrDone
		}
		s.closeReadPipes()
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

func (s *osExecStream) allPipesDone() <-chan struct{} {
	ch := make(chan struct{})
	go func() {
		<-s.readerDone
		<-s.stderrDone
		close(ch)
	}()
	return ch
}

func (s *osExecStream) closeReadPipes() {
	s.pipeCloseOnce.Do(func() {
		_ = s.stdout.Close()
		_ = s.stderr.Close()
	})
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
	if s.stdinClosed.Load() {
		return errors.New("runtimeenv: exec stdin closed")
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.stdinClosed.Load() {
		return errors.New("runtimeenv: exec stdin closed")
	}
	_, err := s.stdin.Write(p)
	return err
}

func (s *osExecStream) CloseStdin() error {
	s.stdinClosed.Store(true)
	var err error
	s.stdinCloseOnce.Do(func() {
		err = s.stdin.Close()
	})
	return err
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
		// Kill the child process group BEFORE closing stdin so a concurrent
		// Write blocked on a full stdin pipe can never deadlock Close or ctx cancel.
		if s.procCtrl != nil {
			_ = s.procCtrl.KillGroup()
		} else if s.cmd.Process != nil {
			_ = s.cmd.Process.Kill()
		}
		_ = s.CloseStdin()
	})
	select {
	case <-s.waitDone:
	case <-time.After(execCloseWaitDelay):
		s.closeReadPipes()
		select {
		case <-s.waitDone:
		case <-time.After(execCloseWaitDelay):
		}
	}
	return nil
}

// runOSOnce executes a short-lived auxiliary command with process-group / Windows
// Job Object containment and bounded pipe drain after exit or ctx cancellation so
// neither Windows .cmd wrappers nor escaped setsid grandchildren can hang RunOnce.
func runOSOnce(ctx context.Context, spec runtime.LaunchSpec, mergedEnv map[string]string) ([]byte, []byte, int, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, -1, err
	}
	if len(spec.Argv) == 0 {
		return nil, nil, 0, errors.New("runtimeenv: RunOnce requires non-empty argv")
	}

	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		return nil, nil, -1, err
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		return nil, nil, -1, err
	}
	closeAll := func() {
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		_ = stderrR.Close()
		_ = stderrW.Close()
	}

	cmd := exec.Command(spec.Argv[0], spec.Argv[1:]...)
	sysproc.HideWindow(cmd)
	configureExecProcess(cmd)
	if spec.Cwd != "" {
		cmd.Dir = spec.Cwd
	}
	cmd.Env = mapToEnviron(mergedEnv)
	cmd.Stdout = stdoutW
	cmd.Stderr = stderrW

	if err := cmd.Start(); err != nil {
		closeAll()
		return nil, nil, -1, err
	}
	_ = stdoutW.Close()
	_ = stderrW.Close()

	ctrl, err := attachExecProcess(cmd)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = stdoutR.Close()
		_ = stderrR.Close()
		_ = cmd.Wait()
		return nil, nil, -1, err
	}
	defer func() { _ = ctrl.Close() }()

	var closePipesOnce sync.Once
	closeReadPipes := func() {
		closePipesOnce.Do(func() {
			_ = stdoutR.Close()
			_ = stderrR.Close()
		})
	}
	defer closeReadPipes()

	var stdoutBuf, stderrBuf bytes.Buffer
	var pipeWG sync.WaitGroup
	pipeWG.Add(2)
	go func() {
		defer pipeWG.Done()
		_, _ = io.Copy(&stdoutBuf, stdoutR)
	}()
	go func() {
		defer pipeWG.Done()
		_, _ = io.Copy(&stderrBuf, stderrR)
	}()
	pipesDone := make(chan struct{})
	go func() {
		pipeWG.Wait()
		close(pipesDone)
	}()

	waitCh := make(chan error, 1)
	go func() {
		waitCh <- cmd.Wait()
	}()

	var waitErr error
	var canceled bool
	select {
	case waitErr = <-waitCh:
	case <-ctx.Done():
		canceled = true
		_ = ctrl.KillGroup()
		select {
		case waitErr = <-waitCh:
		case <-time.After(execCloseWaitDelay):
		}
	}

	select {
	case <-pipesDone:
	case <-time.After(execCloseWaitDelay):
		closeReadPipes()
		select {
		case <-pipesDone:
		case <-time.After(execCloseWaitDelay):
		}
	}

	if canceled {
		return stdoutBuf.Bytes(), stderrBuf.Bytes(), -1, ctx.Err()
	}
	if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			return stdoutBuf.Bytes(), stderrBuf.Bytes(), exitErr.ExitCode(), nil
		}
		return stdoutBuf.Bytes(), stderrBuf.Bytes(), -1, waitErr
	}
	return stdoutBuf.Bytes(), stderrBuf.Bytes(), 0, nil
}

var _ runtime.ExecStream = (*osExecStream)(nil)
