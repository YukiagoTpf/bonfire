//go:build windows

package holder

import (
	"os/exec"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestConfigureAgentProcessStartsSuspended(t *testing.T) {
	command := exec.Command("cmd.exe", "/c", "exit", "0")
	configureAgentProcess(command)
	if command.SysProcAttr == nil || command.SysProcAttr.CreationFlags&windows.CREATE_SUSPENDED == 0 {
		t.Fatal("agent process is not configured to start suspended")
	}
}

func TestJobKillOnCloseCanBeClearedForNormalExit(t *testing.T) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(job)
	if err := setJobKillOnClose(job, true); err != nil {
		t.Fatal(err)
	}
	if !jobKillsOnClose(t, job) {
		t.Fatal("agent job does not kill descendants when the holder crashes")
	}
	if err := setJobKillOnClose(job, false); err != nil {
		t.Fatal(err)
	}
	if jobKillsOnClose(t, job) {
		t.Fatal("normal exit left KILL_ON_JOB_CLOSE enabled")
	}
}

func jobKillsOnClose(t *testing.T, job windows.Handle) bool {
	t.Helper()
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	if err := windows.QueryInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)),
		uint32(unsafe.Sizeof(limits)),
		nil,
	); err != nil {
		t.Fatal(err)
	}
	return limits.BasicLimitInformation.LimitFlags&windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE != 0
}
