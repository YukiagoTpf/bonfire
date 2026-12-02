package daemon

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const (
	herdrStartTimeout = 15 * time.Second
	herdrPingTimeout  = 500 * time.Millisecond
	herdrPollEvery    = 100 * time.Millisecond
)

var herdrRetryDelays = [...]time.Duration{10 * time.Second, 30 * time.Second, 2 * time.Minute, 5 * time.Minute}

type herdrAttempt struct {
	done chan struct{}
	err  error
}

// A starter belongs to one environment. Its lifetime is set before that
// environment begins taking requests. Canceling one waiter only ends its wait.
type herdrStarter struct {
	life         context.Context
	disabled     bool
	ping         func(context.Context) error
	find         func() (string, error)
	version      func(context.Context, string) (string, error)
	spawn        func(context.Context, string) (<-chan error, error)
	logTail      func() string
	status       func(context.Context, pb.EnvStatus)
	now          func() time.Time
	startTimeout time.Duration

	mu      sync.Mutex
	attempt *herdrAttempt
	// Only the goroutine running the current attempt uses these fields.
	retryAt  time.Time
	failures int
	last     error
	child    <-chan error
}

func newHerdrStarter(cfg *Config, hc *herdr.Client, env *Env, logPath string) *herdrStarter {
	return &herdrStarter{
		disabled: cfg.HerdrAutostart != nil && !*cfg.HerdrAutostart,
		ping: func(ctx context.Context) error {
			_, err := hc.Ping(ctx)
			return err
		},
		find: func() (string, error) { return findHerdr(cfg.HerdrPath) },
		version: func(ctx context.Context, path string) (string, error) {
			ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			return programOutput(ctx, path, "--version")
		},
		spawn: func(ctx context.Context, path string) (<-chan error, error) {
			return spawnHerdr(ctx, path, hc.Path, logPath)
		},
		logTail: func() string { return herdrLogTail(logPath) },
		status:  env.setStarterStatus,
		now:     time.Now, startTimeout: herdrStartTimeout,
	}
}

func (s *herdrStarter) Ensure(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	a := s.attempt
	if a == nil {
		a = &herdrAttempt{done: make(chan struct{})}
		s.attempt = a
		go s.run(a)
	}
	s.mu.Unlock()
	select {
	case <-a.done:
		return a.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *herdrStarter) run(a *herdrAttempt) {
	ctx, cancel := context.WithTimeout(s.life, s.startTimeout)
	a.err = s.ensure(ctx)
	cancel()

	status := pb.EnvStatus_ENV_STATUS_HOST_DOWN
	if a.err == nil {
		status = pb.EnvStatus_ENV_STATUS_ONLINE
	}
	s.reportStatus(s.life, status)
	s.mu.Lock()
	s.attempt = nil
	close(a.done)
	s.mu.Unlock()
}

func (s *herdrStarter) reportStatus(ctx context.Context, status pb.EnvStatus) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	s.status(ctx, status)
}

func (s *herdrStarter) pingHost(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, herdrPingTimeout)
	defer cancel()
	return s.ping(ctx)
}

func (s *herdrStarter) ensure(ctx context.Context) error {
	if s.pingHost(ctx) == nil {
		s.failures, s.last, s.retryAt = 0, nil, time.Time{}
		return nil
	}
	if s.now().Before(s.retryAt) {
		return s.last
	}
	problem := s.start(ctx)
	if problem == nil {
		s.failures, s.last, s.retryAt = 0, nil, time.Time{}
		return nil
	}
	// Look up missing or outdated binaries again on the next request.
	if problem.Msg.GetHostProblem().GetKind() == pb.HostProblemKind_HOST_PROBLEM_KIND_START_FAILED {
		s.last = problem
		s.retryAt = s.now().Add(herdrRetryDelays[s.failures])
		s.failures = min(s.failures+1, len(herdrRetryDelays)-1)
	}
	return problem
}

func (s *herdrStarter) start(ctx context.Context) *protocol.Error {
	const (
		missing = pb.HostProblemKind_HOST_PROBLEM_KIND_MISSING
		old     = pb.HostProblemKind_HOST_PROBLEM_KIND_TOO_OLD
		off     = pb.HostProblemKind_HOST_PROBLEM_KIND_AUTOSTART_OFF
	)
	if err := ctx.Err(); err != nil {
		return s.startFailed("", err)
	}
	path, err := s.find()
	if err != nil {
		return herdrProblem(missing, "", "", "Install herdr "+minHerdrVersion()+" or newer and make it available on PATH or set herdr_path.")
	}
	out, err := s.version(ctx, path)
	v, version, ok := parseVersion(out)
	if err != nil || !ok || older(v, MinHerdr) {
		return herdrProblem(old, version, "", "The installed herdr version is too old or could not be checked. Update herdr to "+minHerdrVersion()+" or newer.")
	}
	if s.disabled {
		return herdrProblem(off, version, "", "Herdr is not running. Start it or set herdr_autostart = true in config.toml and restart Bonfire.")
	}
	s.reportStatus(ctx, pb.EnvStatus_ENV_STATUS_HOST_STARTING)
	// A timed-out process may still be starting. Recheck it on demand
	// instead of starting a second server while the first can still bind.
	if s.child != nil {
		select {
		case <-s.child:
			s.child = nil
		default:
		}
	}
	if s.child == nil {
		s.child, err = s.spawn(ctx, path)
		if err != nil {
			return s.startFailed(version, err)
		}
	}

	t := time.NewTicker(herdrPollEvery)
	defer t.Stop()
	for {
		if s.pingHost(ctx) == nil {
			return nil
		}
		select {
		case err := <-s.child:
			s.child = nil
			// A server opened in a terminal can win the race for the socket.
			if s.pingHost(ctx) == nil {
				return nil
			}
			if err == nil {
				err = errors.New("herdr server exited before answering")
			}
			return s.startFailed(version, err)
		case <-ctx.Done():
			return s.startFailed(version, fmt.Errorf("herdr server did not answer: %w", ctx.Err()))
		case <-t.C:
		}
	}
}

func (s *herdrStarter) startFailed(version string, err error) *protocol.Error {
	detail := err.Error()
	if tail := s.logTail(); tail != "" {
		detail += "\n" + tail
	}
	return herdrProblem(pb.HostProblemKind_HOST_PROBLEM_KIND_START_FAILED, version, detail,
		"Herdr did not start. Check herdr-server.log in your Bonfire home, then try again or start herdr manually.")
}

func herdrProblem(kind pb.HostProblemKind, version, detail, message string) *protocol.Error {
	return &protocol.Error{Msg: &pb.Error{
		Code: protocol.CodeHostUnavailable, Message: message,
		Detail: &pb.Error_HostProblem{HostProblem: &pb.HostProblem{
			Kind: kind, Version: version, MinVersion: minHerdrVersion(), Detail: detail,
		}},
	}}
}
