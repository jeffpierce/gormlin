//go:build windows

package jobprocess

import (
	"context"
	"errors"
	"strconv"
	"time"
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/hostprocess"
	"github.com/jeffpierce/gormlin/internal/sandbox"
	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/sys/windows"
)

func (l *Launcher) Start(ctx context.Context, spec seam.JobProcessSpec, sink seam.JobOutputSink) (out seam.JobProcess, retErr error) {
	started := time.Now()
	if err := ctx.Err(); err != nil {
		return nil, failure("before_creation", err)
	}
	prepared, err := prepareSpec(spec)
	if err != nil {
		return nil, err
	}
	project := spec.Confinement == seam.ConfineProject
	if project && spec.WindowsEnvironment == 0 {
		return nil, seam.ProjectReadUnavailable("The launch carries no process security environment.")
	}
	prepared.environment = windows.Handle(spec.WindowsEnvironment)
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
	var starts *startWatch
	if project {
		if err := limitProcesses(job, maxProjectProcesses); err != nil {
			windows.CloseHandle(job)
			return nil, err
		}
		starts = watchStarts(job, l.log)
	}
	io, err := createPipes()
	if err != nil {
		starts.finish()
		windows.CloseHandle(job)
		return nil, err
	}
	created := false
	defer func() {
		retErr = errors.Join(retErr, io.closeChildEnds())
		if !created {
			starts.finish()
			retErr = errors.Join(retErr, io.closeReaders(), windows.CloseHandle(job))
		}
	}()
	// A packaged child may sit in an older job's shared environment until
	// newProcess registers its own job; that job's termination waits for us.
	launchesInFlight.Add(1)
	defer launchesInFlight.Add(-1)
	// The deferred cleanup reads job when it runs: a job the fallback replaced
	// was already closed, and the replacement is the one owned from here on.
	pi, contained, err := createContainedProcess(ctx, prepared, token, &job, io)
	if err != nil {
		if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			l.log.Warn("job process not created", append(append([]any{"module", "jobs",
				"confinement", string(spec.Confinement)}, contained.logFields(prepared.name)...), errorFields(err)...)...)
			if project {
				err = errors.Join(seam.ProjectReadUnavailable("Windows did not start "+prepared.name+" in it: "+err.Error()), err)
			}
		}
		return nil, err
	}
	// From this boundary onward every return transfers the created owner, even
	// when setup fails. No cleanup request is mistaken for observed termination.
	created = true
	var c, e, k, u windows.Filetime
	identityErr := windows.GetProcessTimes(pi.Process, &c, &e, &k, &u)
	id := seam.HostProcessIdentity{MachineID: owner.MachineID, PID: pi.ProcessId}
	if identityErr == nil {
		id.CreationToken = strconv.FormatUint(uint64(c.HighDateTime)<<32|uint64(c.LowDateTime), 10)
	}
	var launchErr error
	if identityErr != nil {
		launchErr = failure("root_identity_after_creation", identityErr)
	}
	if project && launchErr == nil {
		if err := sandbox.VerifyProjectProcess(pi.Process); err != nil {
			launchErr = seam.ProjectReadUnavailable(err.Error())
		} else if !inJob(pi.Process, job) {
			launchErr = seam.ProjectReadUnavailable("Windows did not put the child in its job, so it could not be stopped.")
		}
	}
	// Membership is already established, at creation or by assignment while
	// suspended. Suspension now only protects the identity/setup boundary.
	if launchErr == nil {
		if _, err = windows.ResumeThread(pi.Thread); err != nil {
			launchErr = failure("resume_thread", err)
		}
	}
	thread := pi.Thread
	if err = windows.CloseHandle(thread); err != nil {
		launchErr = errors.Join(launchErr, failure("thread_handle_close_after_creation", err))
	} else {
		thread = 0
	}
	launchErr = errors.Join(launchErr, io.closeChildEnds())
	p := newProcess(job, pi.Process, thread, true, id, io, sink, l.log, starts)
	fields := append([]any{"module", "jobs", "pid", id.PID, "creation_token", id.CreationToken},
		contained.logFields(prepared.name)...)
	fields = append(fields, "membership_confirmed", true,
		"kill_on_close", true, "confinement", string(spec.Confinement),
		"root_packaged", packaged(pi.Process), "elapsed_ms", time.Since(started).Milliseconds())
	if launchErr != nil {
		l.log.Error("created process setup incomplete; ownership transferred for cleanup", append(fields, errorFields(launchErr)...)...)
		return p, launchErr
	}
	l.log.Info("job process created", fields...)
	if spec.OnStarted != nil {
		spec.OnStarted(ctx, int(id.PID), spec.Job)
	}

	return p, nil
}

var procGetPackageFullName = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetPackageFullName")

// packaged reports whether process runs with package identity, as a
// Microsoft Store app does; its package's job then encloses ours.
func packaged(process windows.Handle) bool {
	var length uint32
	r, _, _ := procGetPackageFullName.Call(uintptr(process), uintptr(unsafe.Pointer(&length)), 0)
	return windows.Errno(r) == windows.ERROR_INSUFFICIENT_BUFFER
}

// maxProjectProcesses stops a runaway tree. When Gormlin itself runs with a
// Store app's identity, the shell of Git for Windows 2.98 starts itself over
// instead of forking inside the sandbox, thousands of times.
const maxProjectProcesses = 1024

func limitProcesses(job windows.Handle, most uint32) error {
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_ACTIVE_PROCESS
	limits.BasicLimitInformation.ActiveProcessLimit = most
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		return failure("job_process_limit", err)
	}
	return nil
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
