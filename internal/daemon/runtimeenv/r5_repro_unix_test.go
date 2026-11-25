//go:build !windows

package runtimeenv_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
)

// deadPID returns a PID that is not running right now.
func deadPID(t *testing.T) int {
	t.Helper()
	c := exec.Command("true")
	if err := c.Run(); err != nil {
		t.Fatal(err)
	}
	return c.Process.Pid
}

// unrelatedGroupLeader starts a process in its own process group (like any
// shell job, launchd app, or herdr pane) that has nothing to do with bonfire.
func unrelatedGroupLeader(t *testing.T) *exec.Cmd {
	t.Helper()
	c := exec.Command("sleep", "60")
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Process.Kill(); _, _ = c.Process.Wait() })
	return c
}

// otherUserGroupLeader returns a pid owned by another user (root) that leads
// its own process group and is not pid 1, for tests that need a process this
// user may not signal. Never use pid 1 for that: should the identity checks
// in front of a group signal ever be broken, kill(-1) reaches every process
// this user owns, whereas a root group only answers EPERM.
func otherUserGroupLeader(t *testing.T) int {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root may signal any process")
	}
	out, err := exec.Command("ps", "-axo", "pid=,pgid=,uid=").Output()
	if err != nil {
		t.Skipf("ps: %v", err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) != 3 || f[2] != "0" || f[0] != f[1] {
			continue
		}
		pid, err := strconv.Atoi(f[0])
		if err != nil || pid <= 1 {
			continue
		}
		if errors.Is(runtimeenv.SignalTestProcess(t, pid, 0), syscall.EPERM) && !discovery.ProcessStartedAt(pid).IsZero() {
			return pid
		}
	}
	t.Skip("no root-owned process group leader other than pid 1")
	return 0
}

// staleHolder writes the holder.json a crashed / SIGKILLed / pre-reboot holder
// leaves behind: status still "running", agent_pid pointing at a PID the
// kernel has since handed to someone else.
func staleHolder(t *testing.T, home, id string, agentPID int) {
	t.Helper()
	dir := filepath.Join(home, "sessions", "s_stale__"+id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	started := time.Now().Add(-1 * time.Hour)
	meta := discovery.Metadata{
		HolderID:         id,
		PID:              deadPID(t),
		AgentPID:         agentPID,
		Socket:           filepath.Join(dir, "nope.sock"),
		ProtocolVersion:  1,
		StartedAt:        started,
		ProcessStartedAt: started,
		Status:           discovery.StatusRunning,
	}
	if err := discovery.Write(discovery.Path(dir), meta); err != nil {
		t.Fatal(err)
	}
}

func alive(pid int) bool { return runtimeenv.SignalTestProcess(nil, pid, 0) == nil }

// R5-C: ensureAgentStopped only checks that AgentPID is a group leader that
// started no earlier than the holder. A recycled PID always started later, so
// StopHolder on a stale holder.json SIGTERMs/SIGKILLs an unrelated process
// group of the same user.
func TestR5StopHolderKillsRecycledAgentPIDGroup(t *testing.T) {
	home := t.TempDir()
	victim := unrelatedGroupLeader(t)
	staleHolder(t, home, "deadbeefdeadbeefdeadbeefdeadbeef", victim.Process.Pid)
	mgr := runtimeenv.NewProcessHolderManager(home, "/nonexistent/bonfire-holder")
	exited := make(chan string, 1)
	go func() {
		st, _ := victim.Process.Wait()
		exited <- st.String()
	}()
	err := mgr.StopHolder(context.Background(), "deadbeefdeadbeefdeadbeefdeadbeef", true)
	var how string
	select {
	case how = <-exited:
	case <-time.After(300 * time.Millisecond):
	}
	t.Logf("StopHolder on stale holder.json: err=%v victim exit=%q", err, how)
	if how != "" {
		t.Errorf("StopHolder killed an unrelated process group (pid %d, %s) that merely reused the old agent PID", victim.Process.Pid, how)
	}
}

// R5-D: Cleanup (and the final check in StopHolder) uses checkAgentAliveError,
// which has no identity check at all: a recycled AgentPID that is a group
// leader makes Cleanup refuse forever, so EndSession keeps answering
// "结束会话失败，后台进程仍在运行" for a holder that died long ago.
func TestR5CleanupRefusesOnRecycledAgentPID(t *testing.T) {
	home := t.TempDir()
	victim := unrelatedGroupLeader(t)
	staleHolder(t, home, "cafecafecafecafecafecafecafecafe", victim.Process.Pid)
	mgr := runtimeenv.NewProcessHolderManager(home, "/nonexistent/bonfire-holder")
	err := mgr.Cleanup(context.Background(), "cafecafecafecafecafecafecafecafe")
	t.Logf("Cleanup on stale holder.json whose agent_pid was recycled: err=%v", err)
	if err != nil {
		t.Errorf("Cleanup refuses to delete a dead holder because an unrelated process reused agent_pid: %v", err)
	}
}

// staleHolderPIDs is staleHolder with an explicit holder PID.
func staleHolderPIDs(t *testing.T, home, id string, holderPID, agentPID int) {
	t.Helper()
	dir := filepath.Join(home, "sessions", "s_stale__"+id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	started := time.Now().Add(-1 * time.Minute)
	// A start record an hour before whatever process has the pid now: the
	// record is of an earlier process, so the identity check has something
	// to compare and must find it recycled (R6 low 7).
	earlier := func(pid int) time.Time {
		if at := discovery.ProcessStartedAt(pid); !at.IsZero() {
			return at.Add(-time.Hour)
		}
		return started
	}
	meta := discovery.Metadata{
		HolderID:         id,
		PID:              holderPID,
		AgentPID:         agentPID,
		Socket:           filepath.Join(dir, "nope.sock"),
		ProtocolVersion:  1,
		StartedAt:        started,
		ProcessStartedAt: earlier(holderPID),
		Status:           discovery.StatusRunning,
	}
	if agentPID > 0 {
		meta.AgentProcessStartedAt = earlier(agentPID)
	}
	if err := discovery.Write(discovery.Path(dir), meta); err != nil {
		t.Fatal(err)
	}
}

// R5-E: checkHolderProcess returns procPermDenied on EPERM before comparing the
// start identity (which ps / /proc can read for any user's process). A holder
// PID recycled by a root process is reported as "no permission",
// so Cleanup and StopHolder fail forever and EndSession tells the user to kill
// the process as admin, although the holder died long ago.
func TestR5HolderPIDReusedByRootReportsPermissionDenied(t *testing.T) {
	home := t.TempDir()
	staleHolderPIDs(t, home, "11111111111111111111111111111111", otherUserGroupLeader(t), 0)
	mgr := runtimeenv.NewProcessHolderManager(home, "/nonexistent/bonfire-holder")
	cerr := mgr.Cleanup(context.Background(), "11111111111111111111111111111111")
	serr := mgr.StopHolder(context.Background(), "11111111111111111111111111111111", true)
	t.Logf("holder pid recycled by launchd/init: Cleanup=%v StopHolder=%v", cerr, serr)
	if cerr != nil || serr != nil {
		t.Errorf("stale holder whose PID now belongs to a root process cannot be cleaned up (Cleanup=%v, StopHolder=%v)", cerr, serr)
	}
}

// R5-F: same for agent_pid: agentGroupGone treats EPERM as "permission
// problem" without any identity check.
func TestR5AgentPIDReusedByRootReportsPermissionDenied(t *testing.T) {
	home := t.TempDir()
	staleHolderPIDs(t, home, "22222222222222222222222222222222", deadPID(t), otherUserGroupLeader(t))
	mgr := runtimeenv.NewProcessHolderManager(home, "/nonexistent/bonfire-holder")
	cerr := mgr.Cleanup(context.Background(), "22222222222222222222222222222222")
	serr := mgr.StopHolder(context.Background(), "22222222222222222222222222222222", true)
	t.Logf("agent pid recycled by launchd/init: Cleanup=%v StopHolder=%v", cerr, serr)
	if cerr != nil || serr != nil {
		t.Errorf("stale holder whose agent_pid now belongs to a root process cannot be cleaned up (Cleanup=%v, StopHolder=%v)", cerr, serr)
	}
}
