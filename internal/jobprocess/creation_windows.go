//go:build windows

package jobprocess

import (
	"context"
	"errors"
	"runtime"
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/psec"
	"golang.org/x/sys/windows"
)

const (
	// Windows SDK WinBase.h: ProcThreadAttributeJobList (13), INPUT (0x20000).
	// x/sys does not currently declare this Windows 10 / Server 2016 attribute.
	procThreadAttributeJobList            = 0x0002000d
	procThreadAttributeDesktopAppPolicy   = 0x00020012
	desktopAppBreakawayEnableProcessTree  = 0x01
	desktopAppBreakawayDisableProcessTree = 0x02
)

// createContainedProcess returns a suspended child that is already a member
// of the job *job holds. Joining at creation is the first choice: the child
// never exists outside the job, so no grandchild can start outside it either.
// CreateProcess refuses a creation-time job list with ERROR_ACCESS_DENIED for
// an App Execution Alias such as a Microsoft Store pwsh. On that one refusal
// the child is created suspended without the list and assigned to a new job
// before its first instruction (see createInNewJob). Every other refusal
// returns unchanged. An alias is never given the job list: created through it,
// the first instance starts the app's session-wide desktop-app environment
// inside this job, and every later instance from any job joins this one too.
// The caller owns *job and pipes throughout, including a
// replaced job; success transfers both PROCESS_INFORMATION handles.
func createContainedProcess(ctx context.Context, prepared preparedSpec, token windows.Token, job *windows.Handle, pipes *processPipes) (windows.ProcessInformation, containment, error) {
	alias := appExecutionAlias(prepared.app)
	prepared.desktopPolicy = rootDesktopPolicy(alias)
	pi, c, err := createContained(ctx, prepared, token, job, pipes, alias)
	c.desktopPolicy = prepared.desktopPolicy
	return pi, c, err
}

func createContained(ctx context.Context, prepared preparedSpec, token windows.Token, job *windows.Handle, pipes *processPipes, alias bool) (windows.ProcessInformation, containment, error) {
	if alias {
		// Never through the job list: the first packaged instance would start
		// the app's session-wide environment inside this job (gormlin_bugs:135).
		pi, err := assignSuspended(ctx, prepared, token, *job, pipes)
		return pi, containment{path: containmentSuspendedAssign, alias: true}, err
	}
	if prepared.environment != 0 {
		// Windows ignores the job list for a child of a security environment:
		// the call succeeds and the child is in no job of ours.
		pi, err := assignSuspended(ctx, prepared, token, *job, pipes)
		return pi, containment{path: containmentSuspendedAssign, environment: true}, err
	}
	pi, err := createSuspendedProcess(ctx, prepared, token, *job, pipes, true)
	if err == nil || !jobListRefused(err) {
		return pi, containment{path: containmentJobList}, err
	}
	return createInNewJob(ctx, prepared, token, job, pipes)
}

// ioReparseTagAppExecLink marks an App Execution Alias (Windows SDK winnt.h).
const ioReparseTagAppExecLink = 0x8000001B

// appExecutionAlias reports whether app is an App Execution Alias, the stub
// through which a packaged app such as the Microsoft Store pwsh is launched.
func appExecutionAlias(app *uint16) bool {
	var data windows.Win32finddata
	h, err := windows.FindFirstFile(app, &data)
	if err != nil {
		return false
	}
	windows.FindClose(h)
	return data.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 && data.Reserved0 == ioReparseTagAppExecLink
}

// jobListRefused reports the creation-time refusal that the suspended
// assignment answers: native creation itself denied with the job list set.
func jobListRefused(err error) bool {
	var detail *Error
	return errors.As(err, &detail) && detail.Stage == "create_process" && errors.Is(detail.Cause, windows.ERROR_ACCESS_DENIED)
}

// createSuspendedProcess creates the child suspended with its stdio handle
// list and desktop-app tree policy, and with the job list when withJobList.
func createSuspendedProcess(ctx context.Context, prepared preparedSpec, token windows.Token, job windows.Handle, pipes *processPipes, withJobList bool) (windows.ProcessInformation, error) {
	var pi windows.ProcessInformation
	count := uint32(2)
	if withJobList {
		count = 3
	}
	if prepared.environment != 0 {
		count++
	}
	attributes, err := windows.NewProcThreadAttributeList(count)
	if err != nil {
		return pi, failure("attribute_list", err)
	}
	handles := []windows.Handle{pipes.input, pipes.outWrite, pipes.errWrite}
	jobs := []windows.Handle{job}
	policy := prepared.desktopPolicy
	if policy == 0 {
		policy = desktopAppBreakawayDisableProcessTree
	}
	defer func() {
		attributes.Delete()
		// UpdateProcThreadAttribute retains pointers, not copies. Their backing
		// storage must remain valid until after attribute-list destruction.
		runtime.KeepAlive(handles)
		runtime.KeepAlive(jobs)
		runtime.KeepAlive(&policy)
		runtime.KeepAlive(&prepared)
	}()
	if err = attributes.Update(windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST, unsafe.Pointer(&handles[0]), uintptr(len(handles))*unsafe.Sizeof(job)); err != nil {
		return pi, failure("stdio_handle_list", err)
	}
	// JOB_LIST associates the child during native creation. The job owner is
	// NOT inherited: only the three stdio handles appear in HANDLE_LIST.
	if withJobList {
		if err = attributes.Update(procThreadAttributeJobList, unsafe.Pointer(&jobs[0]), unsafe.Sizeof(job)); err != nil {
			return pi, failure("creation_job_list", err)
		}
	}
	// A packaged root, such as a Microsoft Store pwsh reached through its App
	// Execution Alias, by default creates its children outside its package's
	// desktop app environment, which takes them out of every job, ours too,
	// still holding the inherited output pipes. DISABLE keeps the tree inside.
	// ENABLE is used only for a non-alias root of a packaged host (see
	// rootDesktopPolicy): the root is then created without that identity.
	if err = attributes.Update(procThreadAttributeDesktopAppPolicy, unsafe.Pointer(&policy), unsafe.Sizeof(policy)); err != nil {
		return pi, failure("desktop_app_policy", err)
	}
	if prepared.environment != 0 {
		if err = attributes.Update(psec.ThreadAttribute, unsafe.Pointer(&prepared.environment), unsafe.Sizeof(prepared.environment)); err != nil {
			return pi, failure("security_environment", err)
		}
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
		return windows.ProcessInformation{}, failure("create_process", err)
	}
	return pi, nil
}
