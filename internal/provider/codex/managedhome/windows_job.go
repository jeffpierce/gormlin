//go:build windows

package managedhome

import (
	"context"
	"errors"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const jobObjectQuery uint32 = 0x0004
const v2OwnerContract = "windows-named-job-list-v1"

func leasePGID(leaseMarker) int { return 0 }

var openJobObjectW = windows.NewLazySystemDLL("kernel32.dll").NewProc("OpenJobObjectW")

// Matches JOBOBJECT_BASIC_ACCOUNTING_INFORMATION: four int64 values followed
// by four DWORD values. Keep the ABI explicit; do not use a guessed struct.
type jobAccounting struct {
	UserTime, KernelTime, ThisPeriodUser, ThisPeriodKernel           int64
	PageFaults, TotalProcesses, ActiveProcesses, TerminatedProcesses uint32
}

func currentSessionID(ctx context.Context) (uint32, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
	}
	var session uint32
	if err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &session); err != nil {
		return 0, err
	}
	return session, nil
}

func probeNamedJob(name string) (state jobState, err error) {
	ptr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return jobUnknown, err
	}
	raw, _, callErr := openJobObjectW.Call(uintptr(jobObjectQuery), 0, uintptr(unsafe.Pointer(ptr)))
	if raw == 0 {
		if errors.Is(callErr, windows.ERROR_FILE_NOT_FOUND) {
			return jobAbsent, nil
		}
		return jobUnknown, callErr
	}
	h := windows.Handle(raw)
	defer func() {
		if closeErr := windows.CloseHandle(h); closeErr != nil && err == nil {
			state, err = jobUnknown, closeErr
		}
	}()
	var info jobAccounting
	if err := windows.QueryInformationJobObject(h, windows.JobObjectBasicAccountingInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil); err != nil {
		return jobUnknown, err
	}
	if info.ActiveProcesses == 0 {
		return jobEmpty, nil
	}
	return jobActive, nil
}

func probeLeaseJob(marker leaseMarker) (jobState, error) { return probeNamedJob(marker.JobName) }

func terminateOrphanJob(ctx context.Context, marker leaseMarker) (err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ptr, err := windows.UTF16PtrFromString(marker.JobName)
	if err != nil {
		return err
	}
	const jobObjectTerminate = 0x0008
	raw, _, callErr := openJobObjectW.Call(uintptr(jobObjectQuery|jobObjectTerminate), 0, uintptr(unsafe.Pointer(ptr)))
	if raw == 0 {
		if errors.Is(callErr, windows.ERROR_FILE_NOT_FOUND) {
			return nil
		}
		return callErr
	}
	job := windows.Handle(raw)
	defer func() { err = errors.Join(err, windows.CloseHandle(job)) }()
	if err := windows.TerminateJobObject(job, 1); err != nil {
		return err
	}
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		var info jobAccounting
		if err := windows.QueryInformationJobObject(job, windows.JobObjectBasicAccountingInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil); err != nil {
			return err
		}
		if info.ActiveProcesses == 0 {
			return nil
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
