package daemon

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

var testHerdrDown = errors.New("socket unavailable")

func stubHerdrStarter(t *testing.T, env *Env) *herdrStarter {
	t.Helper()
	return &herdrStarter{
		life:    t.Context(),
		ping:    func(context.Context) error { return testHerdrDown },
		find:    func() (string, error) { return "/bin/herdr", nil },
		version: func(context.Context, string) (string, error) { return "herdr 0.9.5", nil },
		spawn: func(context.Context, string) (<-chan error, error) {
			t.Error("unexpected spawn")
			return nil, errors.New("unexpected spawn")
		},
		status:  env.setStarterStatus,
		logTail: func() string { return "test server log" },
		now:     time.Now, startTimeout: 3 * time.Second,
	}
}

func assertHerdrProblem(t *testing.T, err error, kind pb.HostProblemKind, version string) *pb.HostProblem {
	t.Helper()
	var pe *protocol.Error
	if !errors.As(err, &pe) || pe.Code() != protocol.CodeHostUnavailable || pe.Msg.GetMessage() == "" {
		t.Fatalf("want host_unavailable, got %v", err)
	}
	p := pe.Msg.GetHostProblem()
	if p.GetKind() != kind || p.GetVersion() != version || p.GetMinVersion() != minHerdrVersion() {
		t.Fatalf("unexpected problem: %v", p)
	}
	return p
}

func TestHerdrStartProblems(t *testing.T) {
	for _, tc := range []struct {
		name, output, version string
		missing, disabled     bool
		versionErr            error
		kind                  pb.HostProblemKind
	}{
		{name: "missing", missing: true, kind: pb.HostProblemKind_HOST_PROBLEM_KIND_MISSING},
		{name: "old", output: "herdr 0.9.1", version: "0.9.1", kind: pb.HostProblemKind_HOST_PROBLEM_KIND_TOO_OLD},
		{name: "unknown", output: "herdr preview", kind: pb.HostProblemKind_HOST_PROBLEM_KIND_TOO_OLD},
		{name: "failed probe", output: "herdr 0.9.5", version: "0.9.5", versionErr: errors.New("exit 1"), kind: pb.HostProblemKind_HOST_PROBLEM_KIND_TOO_OLD},
		{name: "disabled", disabled: true, output: "herdr 0.9.5", version: "0.9.5", kind: pb.HostProblemKind_HOST_PROBLEM_KIND_AUTOSTART_OFF},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := NewEnv("test", nil, nil, nil)
			s := stubHerdrStarter(t, e)
			s.disabled = tc.disabled
			s.version = func(context.Context, string) (string, error) { return tc.output, tc.versionErr }
			if tc.missing {
				s.find = func() (string, error) { return "", errors.New("missing") }
			}
			assertHerdrProblem(t, s.Ensure(t.Context()), tc.kind, tc.version)
			if status := e.Info().GetStatus(); status != pb.EnvStatus_ENV_STATUS_HOST_DOWN {
				t.Fatalf("status %v", status)
			}
			// A manually started server is usable even during failure backoff.
			s.ping = func(context.Context) error { return nil }
			if err := s.Ensure(t.Context()); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestHerdrPreflightProblemsDoNotBackOff(t *testing.T) {
	const (
		missing = pb.HostProblemKind_HOST_PROBLEM_KIND_MISSING
		old     = pb.HostProblemKind_HOST_PROBLEM_KIND_TOO_OLD
		off     = pb.HostProblemKind_HOST_PROBLEM_KIND_AUTOSTART_OFF
	)
	for _, kind := range []pb.HostProblemKind{missing, old, off} {
		t.Run(kind.String(), func(t *testing.T) {
			s := stubHerdrStarter(t, NewEnv("test", nil, nil, nil))
			s.now = func() time.Time { return time.Unix(0, 0) }
			installed, version, ready := kind != missing, "0.9.5", false
			if kind == old {
				version = "0.9.1"
			}
			s.disabled = kind == off
			s.find = func() (string, error) {
				if !installed {
					return "", errors.New("not installed")
				}
				return "/bin/herdr", nil
			}
			s.version = func(context.Context, string) (string, error) { return version, nil }
			s.ping = func(context.Context) error {
				if ready {
					return nil
				}
				return testHerdrDown
			}
			if kind != off {
				s.spawn = func(context.Context, string) (<-chan error, error) {
					ready = true
					return make(chan error), nil
				}
			}
			foundVersion := version
			if !installed {
				foundVersion = ""
			}
			assertHerdrProblem(t, s.Ensure(t.Context()), kind, foundVersion)
			installed, version = true, "0.9.6"
			err := s.Ensure(t.Context())
			if kind == off {
				assertHerdrProblem(t, err, off, version)
			} else if err != nil {
				t.Fatalf("newly installed herdr was not rechecked: %v", err)
			}
		})
	}
}

func TestStdioStackStartsHerdrOnlyOnRequest(t *testing.T) {
	home := t.TempDir()
	off := false
	cfg := &Config{
		HerdrSocket: filepath.Join(home, "herdr.sock"),
		HerdrPath:   filepath.Join(home, "herdr"),
		Launchers:   DefaultLaunchers(),
		Avatars:     Avatars{PickEmoji: &off, RepoAvatars: &off},
		Digest:      Digest{Enabled: &off},
	}
	const envID = "wsl:example"
	st, err := buildStack(envID, home, cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	pinged := make(chan struct{}, 2)
	s := stubHerdrStarter(t, st.env)
	s.ping = func(context.Context) error {
		pinged <- struct{}{}
		return testHerdrDown
	}
	s.find = func() (string, error) { return "", errors.New("not installed") }
	st.actions.starter = s
	st.run(ctx) // the startup path used by RunEnv for stdio
	defer func() {
		cancel()
		<-st.env.stopped
	}()
	select {
	case <-pinged:
		t.Fatal("stdio stack called Ensure at startup")
	case <-time.After(150 * time.Millisecond):
	}
	_, err = st.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
		EnvId: envID, Cwd: home, Launcher: "claude",
	}}})
	assertHerdrProblem(t, err, pb.HostProblemKind_HOST_PROBLEM_KIND_MISSING, "")
	select {
	case <-pinged:
	default:
		t.Fatal("StartSession did not check herdr")
	}
}

type herdrWaitContext struct {
	context.Context
	waiting chan<- struct{}
}

func (c herdrWaitContext) Done() <-chan struct{} {
	c.waiting <- struct{}{}
	return c.Context.Done()
}

func TestHerdrStartSingleFlightAndStatus(t *testing.T) {
	e := NewEnv("test", nil, nil, nil)
	up := &fakeUplink{}
	e.uplink = up
	s := stubHerdrStarter(t, e)
	var ready atomic.Bool
	s.ping = func(context.Context) error {
		if ready.Load() {
			return nil
		}
		return testHerdrDown
	}
	var starts atomic.Int32
	entered := make(chan struct{}, 1)
	s.spawn = func(context.Context, string) (<-chan error, error) {
		starts.Add(1)
		entered <- struct{}{}
		return make(chan error), nil
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	waiter, cancelWaiter := context.WithCancel(ctx)
	defer cancelWaiter()
	first := make(chan error, 1)
	go func() { first <- s.Ensure(waiter) }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("spawn was not called")
	}
	e.setHostUp(ctx, false)
	if status := e.Info().GetStatus(); status != pb.EnvStatus_ENV_STATUS_HOST_STARTING || e.Idle() {
		t.Fatalf("snapshot changed starting status: %v", status)
	}
	const callers = 8
	results := make(chan error, callers)
	waiting := make(chan struct{}, callers)
	for range callers {
		go func() { results <- s.Ensure(herdrWaitContext{ctx, waiting}) }()
	}
	for range callers {
		select {
		case <-waiting:
		case <-ctx.Done():
			t.Fatal("callers did not join the startup attempt")
		}
	}
	if starts.Load() != 1 {
		t.Fatalf("spawned %d times before the server answered", starts.Load())
	}
	cancelWaiter()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Fatalf("first waiter: %v", err)
	}
	ready.Store(true)
	for range callers {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if starts.Load() != 1 {
		t.Fatalf("spawned %d times", starts.Load())
	}
	var statuses []pb.EnvStatus
	for _, ev := range up.snapshot() {
		statuses = append(statuses, ev.GetEnvUpdate().GetEnv().GetStatus())
	}
	if !slices.Equal(statuses, []pb.EnvStatus{pb.EnvStatus_ENV_STATUS_HOST_STARTING, pb.EnvStatus_ENV_STATUS_ONLINE}) {
		t.Fatalf("status updates %v", statuses)
	}
}

func TestHerdrStartBackoff(t *testing.T) {
	e := NewEnv("test", nil, nil, nil)
	up := &fakeUplink{}
	e.uplink = up
	s := stubHerdrStarter(t, e)
	now := time.Unix(0, 0)
	s.now = func() time.Time { return now }
	starts := 0
	s.spawn = func(context.Context, string) (<-chan error, error) {
		starts++
		exit := make(chan error, 1)
		exit <- errors.New("exit status 1")
		close(exit)
		return exit, nil
	}
	fail := func() {
		t.Helper()
		p := assertHerdrProblem(t, s.Ensure(t.Context()), pb.HostProblemKind_HOST_PROBLEM_KIND_START_FAILED, "0.9.5")
		if !strings.Contains(p.GetDetail(), "exit status 1\ntest server log") {
			t.Fatal(p)
		}
	}
	for i, delay := range []time.Duration{10 * time.Second, 30 * time.Second, 2 * time.Minute, 5 * time.Minute, 5 * time.Minute} {
		fail()
		now = now.Add(delay - time.Nanosecond)
		fail()
		if starts != i+1 {
			t.Fatalf("spawn count %d during backoff %v", starts, delay)
		}
		now = now.Add(time.Nanosecond)
	}
	first := up.snapshot()
	if want := []pb.EnvStatus{pb.EnvStatus_ENV_STATUS_HOST_STARTING, pb.EnvStatus_ENV_STATUS_HOST_DOWN}; len(first) < 2 ||
		first[0].GetEnvUpdate().GetEnv().GetStatus() != want[0] || first[1].GetEnvUpdate().GetEnv().GetStatus() != want[1] {
		t.Fatalf("failure status updates %v", first)
	}
	s.ping = func(context.Context) error { return nil }
	if err := s.Ensure(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.ping = func(context.Context) error { return testHerdrDown }
	fail()
	now = now.Add(10 * time.Second)
	fail()
	if starts != 7 {
		t.Fatalf("success did not reset backoff, got %d starts", starts)
	}
}

func TestHerdrStartTimesOutWithoutRespawningLiveChild(t *testing.T) {
	s := stubHerdrStarter(t, NewEnv("test", nil, nil, nil))
	now := time.Unix(0, 0)
	s.now = func() time.Time { return now }
	s.startTimeout = 150 * time.Millisecond
	child := make(chan error)
	starts := 0
	s.spawn = func(context.Context, string) (<-chan error, error) {
		starts++
		return child, nil
	}
	defer close(child)
	for range 2 {
		p := assertHerdrProblem(t, s.Ensure(t.Context()), pb.HostProblemKind_HOST_PROBLEM_KIND_START_FAILED, "0.9.5")
		if !strings.Contains(p.GetDetail(), "did not answer") {
			t.Fatal(p)
		}
		now = now.Add(time.Minute)
	}
	if starts != 1 {
		t.Fatalf("spawned %d times while child was alive", starts)
	}
}

func TestStartSessionWaitsForHerdr(t *testing.T) {
	r := newActionRig(t)
	s := stubHerdrStarter(t, r.env)
	r.act.starter = s
	var ready atomic.Bool
	s.ping = func(context.Context) error {
		if ready.Load() {
			return nil
		}
		return testHerdrDown
	}
	started := make(chan struct{})
	s.spawn = func(context.Context, string) (<-chan error, error) {
		close(started)
		return make(chan error), nil
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := r.act.StartSession(ctx, &pb.StartSession{Cwd: "/home/me/proj", ResumeAgentSessionId: "claude:past"})
		done <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("start did not reach the spawner")
	}
	if log := r.host.sentLog(); len(log) != 0 {
		t.Fatalf("opened a pane before herdr answered: %v", log)
	}
	ready.Store(true)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	log := r.host.sentLog()
	if countPrefix(log, "tab w1") != 1 || !strings.Contains(log[len(log)-1], "claude --resume past") {
		t.Fatalf("resume did not open a pane: %v", log)
	}
}

func TestStartSessionReturnsHerdrProblem(t *testing.T) {
	r := newActionRig(t)
	s := stubHerdrStarter(t, r.env)
	s.disabled = true
	r.act.starter = s
	st := &stack{actions: r.act}
	reply, err := st.HandleRequest(t.Context(), &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
		Cwd: "/home/me/proj", Launcher: "claude",
	}}})
	assertHerdrProblem(t, err, pb.HostProblemKind_HOST_PROBLEM_KIND_AUTOSTART_OFF, "0.9.5")
	if reply != nil || len(r.host.sentLog()) != 0 {
		t.Fatalf("unexpected start: reply=%v host calls=%v", reply, r.host.sentLog())
	}
}
