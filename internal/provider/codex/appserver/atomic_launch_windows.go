//go:build windows

package appserver

import (
	"errors"
	"fmt"
	"os"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	procThreadAttributeHandleList = 0x00020002
	procThreadAttributeJobList    = 0x0002000d
	createUnicodeEnvironment      = 0x00000400
)

var createJobObjectW = windows.NewLazySystemDLL("kernel32.dll").NewProc("CreateJobObjectW")

type windowsProcessTree struct {
	job           windows.Handle
	process       windows.Handle
	thread        windows.Handle
	pid           int
	identityValue ProcessIdentity
	stdout        *os.File
	stderr        *os.File
	stderrDone    <-chan struct{}
	closed        bool
	closeErr      error
}

func (t *windowsProcessTree) identity() ProcessIdentity {
	if t == nil {
		return ProcessIdentity{}
	}
	return t.identityValue
}

func startManagedProcess(opts Options) (*windowsProcessTree, *os.File, *os.File, *os.File, error) {
	job, err := createManagedJob(opts.ProcessTreeName)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	cleanupJob := true
	defer func() {
		if cleanupJob {
			_ = windows.CloseHandle(job)
		}
	}()

	childIn, parentIn, err := managedPipe()
	if err != nil {
		return nil, nil, nil, nil, err
	}
	parentOut, childOut, err := managedPipe()
	if err != nil {
		closeHandles(childIn, parentIn)
		return nil, nil, nil, nil, err
	}
	parentErr, childErr, err := managedPipe()
	if err != nil {
		closeHandles(childIn, parentIn, childOut, parentOut)
		return nil, nil, nil, nil, err
	}
	closeParent := true
	defer func() {
		if closeParent {
			closeHandles(childIn, parentIn, childOut, parentOut, childErr, parentErr)
		}
	}()
	for _, h := range []windows.Handle{parentIn, parentOut, parentErr} {
		if err := windows.SetHandleInformation(h, windows.HANDLE_FLAG_INHERIT, 0); err != nil {
			return nil, nil, nil, nil, &processTreeError{cause: "pipe_noninherit"}
		}
	}

	attrs, err := windows.NewProcThreadAttributeList(2)
	if err != nil {
		return nil, nil, nil, nil, &processTreeError{cause: "attribute_list"}
	}
	defer attrs.Delete()
	handles := []windows.Handle{childIn, childOut, childErr}
	if err := attrs.Update(procThreadAttributeHandleList, unsafe.Pointer(&handles[0]), unsafe.Sizeof(handles[0])*uintptr(len(handles))); err != nil {
		return nil, nil, nil, nil, &processTreeError{cause: "attribute_handles"}
	}
	jobValue := job
	if err := attrs.Update(procThreadAttributeJobList, unsafe.Pointer(&jobValue), unsafe.Sizeof(jobValue)); err != nil {
		return nil, nil, nil, nil, &processTreeError{cause: "attribute_job"}
	}

	cmdLine, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(append([]string{opts.CommandBinary}, launchArgs(opts)...)))
	if err != nil {
		return nil, nil, nil, nil, &processTreeError{cause: "command_line"}
	}
	env, err := managedEnvironment(opts.Env)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	var dir *uint16
	if opts.Dir != "" {
		dir, err = windows.UTF16PtrFromString(opts.Dir)
		if err != nil {
			return nil, nil, nil, nil, &processTreeError{cause: "working_directory"}
		}
	}
	si := windows.StartupInfoEx{}
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Flags = windows.STARTF_USESTDHANDLES | windows.STARTF_USESHOWWINDOW
	si.ShowWindow = windows.SW_HIDE
	si.StdInput, si.StdOutput, si.StdErr = childIn, childOut, childErr
	si.ProcThreadAttributeList = attrs.List()
	pi := windows.ProcessInformation{}
	flags := uint32(windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_NO_WINDOW | createUnicodeEnvironment)
	if token := codexToken(); token != 0 {
		err = windows.CreateProcessAsUser(token, nil, cmdLine, nil, nil, true, flags, env, dir, (*windows.StartupInfo)(unsafe.Pointer(&si)), &pi)
	} else {
		err = windows.CreateProcess(nil, cmdLine, nil, nil, true, flags, env, dir, (*windows.StartupInfo)(unsafe.Pointer(&si)), &pi)
	}
	if err != nil {
		return nil, nil, nil, nil, &processTreeError{cause: "process_create"}
	}
	created := true
	defer func() {
		if created {
			closeHandles(pi.Thread, pi.Process)
		}
	}()
	// The returned process/thread and only the returned handles are the owner
	// record. No PID reopen or initial-thread search is permitted.
	identity, err := processIdentity(pi.Process, int(pi.ProcessId))
	if err != nil {
		return nil, nil, nil, nil, errors.Join(err, cleanupFailedNative(job, pi))
	}
	closeHandles(childIn, childOut, childErr)
	childIn, childOut, childErr = 0, 0, 0
	inFile := os.NewFile(uintptr(parentIn), "codex-appserver-stdin")
	outFile := os.NewFile(uintptr(parentOut), "codex-appserver-stdout")
	errFile := os.NewFile(uintptr(parentErr), "codex-appserver-stderr")
	if inFile == nil || outFile == nil || errFile == nil {
		return nil, nil, nil, nil, errors.Join(&processTreeError{cause: "pipe_file"}, cleanupFailedNative(job, pi))
	}
	parentIn, parentOut, parentErr = 0, 0, 0
	tree := &windowsProcessTree{job: job, process: pi.Process, thread: pi.Thread, pid: int(pi.ProcessId), identityValue: identity, stdout: outFile, stderr: errFile}
	cleanupJob = false
	closeParent = false
	created = false
	logProcessTreeDecision(tree.pid, "startup", "atomic_tree_created", "none")
	return tree, inFile, outFile, errFile, nil
}

func createManagedJob(name string) (windows.Handle, error) {
	var namePtr *uint16
	var err error
	if name != "" {
		namePtr, err = windows.UTF16PtrFromString(name)
		if err != nil {
			return 0, &processTreeError{cause: "job_name"}
		}
	}
	raw, _, callErr := createJobObjectW.Call(0, uintptr(unsafe.Pointer(namePtr)))
	job := windows.Handle(raw)
	if errors.Is(callErr, windows.ERROR_ALREADY_EXISTS) {
		if job != 0 {
			_ = windows.CloseHandle(job)
		}
		return 0, &processTreeError{cause: "job_already_exists"}
	}
	if job == 0 {
		return 0, &processTreeError{cause: "job_create"}
	}
	if err := windows.SetHandleInformation(job, windows.HANDLE_FLAG_INHERIT, 0); err != nil {
		_ = windows.CloseHandle(job)
		return 0, &processTreeError{cause: "job_noninherit"}
	}
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		_ = windows.CloseHandle(job)
		return 0, &processTreeError{cause: "job_kill_on_close"}
	}
	return job, nil
}

func managedPipe() (windows.Handle, windows.Handle, error) {
	var r, w windows.Handle
	sa := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), InheritHandle: 1}
	if err := windows.CreatePipe(&r, &w, &sa, 0); err != nil {
		return 0, 0, &processTreeError{cause: "pipe_create"}
	}
	return r, w, nil
}

func managedEnvironment(values []string) (*uint16, error) {
	if values == nil {
		return nil, nil
	}
	block := make([]uint16, 0, 2)
	for _, value := range values {
		units, err := windows.UTF16FromString(value)
		if err != nil {
			return nil, &processTreeError{cause: "environment_nul"}
		}
		block = append(block, units[:len(units)-1]...)
		block = append(block, 0)
	}
	if len(block) == 0 {
		block = []uint16{0, 0}
	} else {
		block = append(block, 0)
	}
	return &block[0], nil
}

func processIdentity(process windows.Handle, pid int) (ProcessIdentity, error) {
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(process, &creation, &exit, &kernel, &user); err != nil {
		return ProcessIdentity{}, &processTreeError{cause: "process_creation_time"}
	}
	token := uint64(creation.HighDateTime)<<32 | uint64(creation.LowDateTime)
	return ProcessIdentity{PID: pid, CreationToken: fmt.Sprintf("%d", token)}, nil
}

func closeHandles(handles ...windows.Handle) {
	for _, h := range handles {
		if h != 0 {
			_ = windows.CloseHandle(h)
		}
	}
}

func cleanupFailedNative(job windows.Handle, pi windows.ProcessInformation) error {
	if job == 0 {
		return newCleanupUncertainError(int(pi.ProcessId), "startup_cleanup", "job_handle_missing")
	}
	_ = windows.TerminateJobObject(job, 1)
	if pi.Process == 0 {
		return waitJobEmpty(job, int(pi.ProcessId))
	}
	result, err := windows.WaitForSingleObject(pi.Process, uint32(processTreeCleanupTimeout/time.Millisecond))
	if err != nil || result != windows.WAIT_OBJECT_0 {
		return newCleanupUncertainError(int(pi.ProcessId), "startup_cleanup", "startup_process_wait")
	}
	return waitJobEmpty(job, int(pi.ProcessId))
}
