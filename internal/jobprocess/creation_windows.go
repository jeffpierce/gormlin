//go:build windows

package jobprocess

import (
	"context"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	// Windows SDK WinBase.h: ProcThreadAttributeJobList (13), INPUT (0x20000).
	// x/sys does not currently declare this Windows 10 / Server 2016 attribute.
	procThreadAttributeJobList            = 0x0002000d
	procThreadAttributeDesktopAppPolicy   = 0x00020012
	desktopAppBreakawayDisableProcessTree = 0x02
)

// createContainedProcess returns a suspended child already in the exact job.
// There is deliberately no create-then-assign fallback: a rejected JOB_LIST or
// incompatible parent/package job is a native launch failure, not an excuse to
// create an uncontained child. The caller owns job/pipes throughout; success
// additionally transfers both PROCESS_INFORMATION handles to that caller.
func createContainedProcess(ctx context.Context, prepared preparedSpec, token windows.Token, job windows.Handle, pipes *processPipes) (windows.ProcessInformation, error) {
	var pi windows.ProcessInformation
	attributes, err := windows.NewProcThreadAttributeList(3)
	if err != nil {
		return pi, failure("attribute_list", err)
	}
	handles := []windows.Handle{pipes.input, pipes.outWrite, pipes.errWrite}
	jobs := []windows.Handle{job}
	policy := uint32(desktopAppBreakawayDisableProcessTree)
	defer func() {
		attributes.Delete()
		// UpdateProcThreadAttribute retains pointers, not copies. Their backing
		// storage must remain valid until after attribute-list destruction.
		runtime.KeepAlive(handles)
		runtime.KeepAlive(jobs)
		runtime.KeepAlive(&policy)
	}()
	if err = attributes.Update(windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST, unsafe.Pointer(&handles[0]), uintptr(len(handles))*unsafe.Sizeof(job)); err != nil {
		return pi, failure("stdio_handle_list", err)
	}
	// JOB_LIST associates the child during native creation. The job owner is
	// NOT inherited: only the three stdio handles appear in HANDLE_LIST.
	if err = attributes.Update(procThreadAttributeJobList, unsafe.Pointer(&jobs[0]), unsafe.Sizeof(job)); err != nil {
		return pi, failure("creation_job_list", err)
	}
	// Preserve the existing desktop-app tree policy. A packaged root must not
	// release descendants from its desktop runtime environment (and our job).
	// This does not claim qualification for an unavailable Store alias.
	if err = attributes.Update(procThreadAttributeDesktopAppPolicy, unsafe.Pointer(&policy), unsafe.Sizeof(policy)); err != nil {
		return pi, failure("desktop_app_policy", err)
	}
	si := windows.StartupInfoEx{ProcThreadAttributeList: attributes.List()}
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Flags = windows.STARTF_USESTDHANDLES | windows.STARTF_USESHOWWINDOW
	si.ShowWindow = windows.SW_HIDE
	si.StdInput, si.StdOutput, si.StdErr = pipes.input, pipes.outWrite, pipes.errWrite
	// Final cancellation boundary. Once native creation succeeds, context
	// cancellation may stop a caller's wait but cannot revoke process ownership.
	if err = ctx.Err(); err != nil {
		return pi, failure("before_creation", err)
	}
	flags := uint32(windows.CREATE_NO_WINDOW | windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT | windows.CREATE_SUSPENDED)
	if token != 0 {
		err = windows.CreateProcessAsUser(token, prepared.app, prepared.command, nil, nil, true, flags, &prepared.env[0], prepared.dir, &si.StartupInfo, &pi)
	} else {
		err = windows.CreateProcess(prepared.app, prepared.command, nil, nil, true, flags, &prepared.env[0], prepared.dir, &si.StartupInfo, &pi)
	}
	runtime.KeepAlive(prepared)
	if err != nil {
		return pi, failure("create_process", err)
	}
	return pi, nil
}
