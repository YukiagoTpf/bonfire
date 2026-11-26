//go:build windows

package holder

import (
	"errors"
	"fmt"
	"os/exec"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

type platformAgentProcess struct {
	mu     sync.Mutex
	job    windows.Handle
	closed bool
}

func configureAgentProcess(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &windows.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_SUSPENDED
}

func attachAgentProcess(cmd *exec.Cmd) (agentProcessController, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	if err := setJobKillOnClose(job, true); err != nil {
		windows.CloseHandle(job)
		return nil, err
	}
	failed := true
	defer func() {
		if failed {
			windows.CloseHandle(job)
		}
	}()
	process, err := windows.OpenProcess(
		windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE,
		false,
		uint32(cmd.Process.Pid),
	)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(process)
	if err := windows.AssignProcessToJobObject(job, process); err != nil {
		return nil, err
	}
	if err := resumeMainThread(uint32(cmd.Process.Pid)); err != nil {
		return nil, err
	}
	failed = false
	return &platformAgentProcess{job: job}, nil
}

func setJobKillOnClose(job windows.Handle, enabled bool) error {
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	if enabled {
		limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	}
	_, err := windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)),
		uint32(unsafe.Sizeof(limits)),
	)
	return err
}

func resumeMainThread(pid uint32) error {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ThreadEntry32{Size: uint32(unsafe.Sizeof(windows.ThreadEntry32{}))}
	if err := windows.Thread32First(snapshot, &entry); err != nil {
		return err
	}
	for {
		if entry.OwnerProcessID == pid {
			thread, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, entry.ThreadID)
			if err != nil {
				return err
			}
			defer windows.CloseHandle(thread)
			if _, err := windows.ResumeThread(thread); err != nil {
				return err
			}
			return nil
		}
		if err := windows.Thread32Next(snapshot, &entry); err != nil {
			if err == windows.ERROR_NO_MORE_FILES {
				break
			}
			return err
		}
	}
	return fmt.Errorf("cannot find main thread for process %d", pid)
}

func (process *platformAgentProcess) ForceKill() error {
	process.mu.Lock()
	defer process.mu.Unlock()
	if process.closed {
		return nil
	}
	return windows.TerminateJobObject(process.job, 1)
}

func (process *platformAgentProcess) Close() error {
	process.mu.Lock()
	defer process.mu.Unlock()
	if process.closed {
		return nil
	}
	process.closed = true
	// A holder crash closes the job with KILL_ON_JOB_CLOSE still set. The
	// normal exit path clears it first so background descendants survive.
	clearErr := setJobKillOnClose(process.job, false)
	closeErr := windows.CloseHandle(process.job)
	return errors.Join(clearErr, closeErr)
}
