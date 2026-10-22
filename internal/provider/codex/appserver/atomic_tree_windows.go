//go:build windows

package appserver

import (
	"github.com/jeffpierce/gormlin/internal/procspawn"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type processTreeAccounting struct {
	UserTime, KernelTime, PeriodUser, PeriodKernel                   int64
	PageFaults, TotalProcesses, ActiveProcesses, TerminatedProcesses uint32
}

func (t *windowsProcessTree) close(_ *procspawn.Cmd) error {
	if t == nil {
		return nil
	}
	if t.closed {
		return t.closeErr
	}
	t.closed = true
	defer func() {
		if t.stdout != nil {
			_ = t.stdout.Close()
			t.stdout = nil
		}
		if t.stderr != nil {
			_ = t.stderr.Close()
			t.stderr = nil
		}
	}()
	if t.job == 0 {
		t.closeErr = newCleanupUncertainError(t.pid, "close", "job_handle_missing")
		return t.closeErr
	}
	if err := windows.TerminateJobObject(t.job, 1); err != nil {
		// Closing a KILL_ON_JOB_CLOSE job is still attempted below, but the
		// uncertainty stays visible to the caller.
		t.closeErr = newCleanupUncertainError(t.pid, "close", "job_terminate")
	}
	logProcessTreeDecision(t.pid, "close", "termination_requested", "none")
	if err := waitHandle(t.process); err != nil && t.closeErr == nil {
		t.closeErr = err
	}
	if err := waitJobEmpty(t.job, t.pid); err != nil && t.closeErr == nil {
		t.closeErr = err
	}
	waitStderrDrain(t.stderrDone)
	if err := windows.CloseHandle(t.thread); err != nil && t.closeErr == nil {
		t.closeErr = newCleanupUncertainError(t.pid, "close", "thread_handle_close")
	}
	t.thread = 0
	if err := windows.CloseHandle(t.process); err != nil && t.closeErr == nil {
		t.closeErr = newCleanupUncertainError(t.pid, "close", "process_handle_close")
	}
	t.process = 0
	if err := windows.CloseHandle(t.job); err != nil && t.closeErr == nil {
		t.closeErr = newCleanupUncertainError(t.pid, "close", "job_handle_close")
	}
	t.job = 0
	if t.closeErr == nil {
		logProcessTreeDecision(t.pid, "close", "tree_closed", "none")
	}
	return t.closeErr
}

func waitHandle(handle windows.Handle) error {
	if handle == 0 {
		return newCleanupUncertainError(0, "close", "process_handle_missing")
	}
	result, err := windows.WaitForSingleObject(handle, uint32(processTreeCleanupTimeout/time.Millisecond))
	if err != nil {
		return newCleanupUncertainError(0, "close", "direct_process_wait")
	}
	if result != windows.WAIT_OBJECT_0 {
		return newCleanupUncertainError(0, "close", "direct_process_wait")
	}
	return nil
}

func waitJobEmpty(job windows.Handle, pid int) error {
	deadline := time.NewTimer(processTreeCleanupTimeout)
	defer deadline.Stop()
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for {
		var info processTreeAccounting
		if err := windows.QueryInformationJobObject(job, windows.JobObjectBasicAccountingInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil); err != nil {
			return newCleanupUncertainError(pid, "close", "job_activity_query")
		}
		if info.ActiveProcesses == 0 {
			logProcessTreeDecision(pid, "close", "tree_empty", "none")
			return nil
		}
		select {
		case <-tick.C:
		case <-deadline.C:
			return newCleanupUncertainError(pid, "close", "job_activity_timeout")
		}
	}
}
