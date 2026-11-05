//go:build windows

package jobprocess

import (
	"context"
	"runtime"
	"strconv"
	"time"
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/hostprocess"
	"github.com/jeffpierce/gormlin/internal/sandbox"
	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/sys/windows"
)

func (l *Launcher) Start(ctx context.Context, spec seam.JobProcessSpec, sink seam.JobOutputSink) (seam.JobProcess, error) {
	started := time.Now()
	if err := ctx.Err(); err != nil {
		return nil, failure("before_creation", err)
	}
	prepared, err := prepareSpec(spec)
	if err != nil {
		return nil, err
	}
	owner, err := hostprocess.Current(ctx)
	if err != nil {
		return nil, failure("machine_identity", err)
	}
	// A declared confinement creates the child with the sandbox token; the
	// child and everything it starts keep that token.
	var token windows.Token
	if spec.Confinement != "" {
		if token, err = sandbox.ChildToken(spec.Confinement); err != nil {
			return nil, failure("sandbox_token", err)
		}
		defer token.Close()
	}
	job, err := createJob()
	if err != nil {
		return nil, err
	}
	io, err := createPipes()
	if err != nil {
		windows.CloseHandle(job)
		return nil, err
	}
	created := false
	defer func() {
		io.closeChildEnds()
		if !created {
			io.closeReaders()
			windows.CloseHandle(job)
		}
	}()
	attributes, err := windows.NewProcThreadAttributeList(2)
	if err != nil {
		return nil, failure("attribute_list", err)
	}
	defer attributes.Delete()
	handles := []windows.Handle{io.input, io.outWrite, io.errWrite}
	if err = attributes.Update(windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST, unsafe.Pointer(&handles[0]), uintptr(len(handles))*unsafe.Sizeof(job)); err != nil {
		return nil, failure("stdio_handle_list", err)
	}
	// A packaged root, such as a Microsoft Store pwsh reached through its App
	// Execution Alias, is already in its package's job when ours is assigned,
	// so ours nests inside that one. By default such a root creates its
	// children outside the package's desktop app environment, which takes them
	// out of every job, ours included, still holding the inherited output
	// pipes. Keeping the tree inside that environment keeps it in our job.
	// For an unpackaged root the policy changed nothing observable.
	policy := uint32(desktopAppBreakawayDisableProcessTree)
	if err = attributes.Update(procThreadAttributeDesktopAppPolicy, unsafe.Pointer(&policy), unsafe.Sizeof(policy)); err != nil {
		return nil, failure("desktop_app_policy", err)
	}
	si := windows.StartupInfoEx{ProcThreadAttributeList: attributes.List()}
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Flags = windows.STARTF_USESTDHANDLES | windows.STARTF_USESHOWWINDOW
	si.ShowWindow = windows.SW_HIDE
	si.StdInput, si.StdOutput, si.StdErr = io.input, io.outWrite, io.errWrite
	// Last context boundary: after native creation this context has no lifetime role.
	if err = ctx.Err(); err != nil {
		return nil, failure("before_creation", err)
	}
	// The child starts suspended and joins the job before its first instruction,
	// so it cannot run or spawn outside the job. A creation-time job list would
	// do the same, but CreateProcess refuses it with ERROR_ACCESS_DENIED for an
	// App Execution Alias such as a Microsoft Store pwsh.
	var pi windows.ProcessInformation
	flags := uint32(windows.CREATE_NO_WINDOW | windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT | windows.CREATE_SUSPENDED)
	if token != 0 {
		err = windows.CreateProcessAsUser(token, prepared.app, prepared.command, nil, nil, true, flags, &prepared.env[0], prepared.dir, &si.StartupInfo, &pi)
	} else {
		err = windows.CreateProcess(prepared.app, prepared.command, nil, nil, true, flags, &prepared.env[0], prepared.dir, &si.StartupInfo, &pi)
	}
	runtime.KeepAlive(prepared)
	runtime.KeepAlive(handles)
	if err != nil {
		return nil, failure("create_process", err)
	}
	if err = windows.AssignProcessToJobObject(job, pi.Process); err != nil {
		windows.TerminateProcess(pi.Process, 1)
		windows.CloseHandle(pi.Thread)
		windows.CloseHandle(pi.Process)
		return nil, failure("creation_containment", err)
	}
	if _, err = windows.ResumeThread(pi.Thread); err != nil {
		// Closing the job on return kills the suspended child.
		windows.CloseHandle(pi.Thread)
		windows.CloseHandle(pi.Process)
		return nil, failure("resume_thread", err)
	}
	created = true
	threadErr := windows.CloseHandle(pi.Thread)
	var c, e, k, u windows.Filetime
	identityErr := windows.GetProcessTimes(pi.Process, &c, &e, &k, &u)
	id := seam.HostProcessIdentity{MachineID: owner.MachineID, PID: pi.ProcessId}
	if identityErr == nil {
		id.CreationToken = strconv.FormatUint(uint64(c.HighDateTime)<<32|uint64(c.LowDateTime), 10)
	}
	io.closeChildEnds()
	p := newProcess(job, pi.Process, id, io, sink, l.log)
	l.log.Info("job process created", "module", "jobs", "pid", id.PID, "creation_token", id.CreationToken,
		"containment", "suspended_job_assign", "kill_on_close", true, "confinement", string(spec.Confinement),
		"root_packaged", packaged(pi.Process), "elapsed_ms", time.Since(started).Milliseconds())
	if identityErr != nil {
		return p, failure("root_identity_after_creation", identityErr)
	}
	if threadErr != nil {
		return p, failure("thread_handle_close_after_creation", threadErr)
	}
	return p, nil
}

const (
	procThreadAttributeDesktopAppPolicy   = 0x00020012 // PROC_THREAD_ATTRIBUTE_DESKTOP_APP_POLICY
	desktopAppBreakawayDisableProcessTree = 0x02       // PROCESS_CREATION_DESKTOP_APP_BREAKAWAY_DISABLE_PROCESS_TREE
)

var procGetPackageFullName = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetPackageFullName")

// packaged reports whether process runs with package identity, as a
// Microsoft Store app does; its package's job then encloses ours.
func packaged(process windows.Handle) bool {
	var length uint32
	r, _, _ := procGetPackageFullName.Call(uintptr(process), uintptr(unsafe.Pointer(&length)), 0)
	return windows.Errno(r) == windows.ERROR_INSUFFICIENT_BUFFER
}

func createJob() (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, failure("job_create", err)
	}
	if err = windows.SetHandleInformation(job, windows.HANDLE_FLAG_INHERIT, 0); err != nil {
		windows.CloseHandle(job)
		return 0, failure("job_noninherit", err)
	}
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)))
	if err != nil {
		windows.CloseHandle(job)
		return 0, failure("job_kill_on_close", err)
	}
	return job, nil
}
