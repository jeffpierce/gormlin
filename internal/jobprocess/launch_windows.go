//go:build windows

package jobprocess

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/hostprocess"
	"github.com/jeffpierce/gormlin/internal/sandbox"
	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/sys/windows"
)

func (l *Launcher) Start(ctx context.Context, spec seam.JobProcessSpec, sink seam.JobOutputSink) (out seam.JobProcess, retErr error) {
	return l.start(ctx, spec, sink, true)
}

func (l *Launcher) start(ctx context.Context, spec seam.JobProcessSpec, sink seam.JobOutputSink, allowFallback bool) (out seam.JobProcess, retErr error) {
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
	if spec.Confinement == seam.ConfineLPAC {
		prepared.lpac, err = makeLPACAttributes(spec.WindowsLPAC)
		if err != nil {
			return nil, err
		}
	} else if spec.Confinement == seam.ConfineAppContainer {
		prepared.lpac, err = makeRegularAppContainerAttributes(spec.WindowsLPAC)
		if err != nil {
			return nil, err
		}
	} else if spec.Confinement != "" {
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
		retErr = errors.Join(retErr, io.closeChildEnds())
		if !created {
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
		if allowFallback && shouldFallbackLPAC(spec, err) {
			cause := lpacFailureCause(err)
			return l.fallbackRegularAppContainer(ctx, spec, sink, cause)
		}
		var refusal seam.TypedError
		if errors.As(err, &refusal) && refusal.Code == seam.CodeProjectReadBoundaryUnavailable {
			l.log.Warn("LPAC creation refused", "module", "sandbox", "receipt", true, "mechanism", "lpac",
				"executable", prepared.name, "cause", refusal.UnderlyingCause.Message,
				"error_code", refusal.Code, "effect", seam.EffectNone)
		} else if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			l.log.Warn("job process not created", append(append([]any{"module", "jobs",
				"confinement", string(spec.Confinement)}, contained.logFields(prepared.name)...), errorFields(err)...)...)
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
	if launchErr == nil && prepared.lpac != nil {
		if err := prepared.lpac.verify(pi.Process); err != nil {
			l.log.Warn("LPAC token verification refused", "module", "sandbox", "receipt", true,
				"pid", id.PID, "mechanism", "lpac", "cause", err, "effect", seam.EffectNone)
			launchErr = seam.WindowsProjectReadUnavailable(err.Error())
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
	if allowFallback && shouldProbeLPACStartup(spec) && launchErr == nil {
		if cause, failed := earlyLPACLoaderFailure(pi.Process, io); failed {
			_ = windows.TerminateJobObject(job, 1)
			_, _ = windows.WaitForSingleObject(pi.Process, windows.INFINITE)
			_ = io.closeChildEnds()
			_ = io.closeReaders()
			_ = windows.CloseHandle(pi.Process)
			_ = windows.CloseHandle(job)
			created = true
			fallbackSpec := spec
			return l.fallbackRegularAppContainer(ctx, fallbackSpec, sink, cause)
		}
	}
	launchErr = errors.Join(launchErr, io.closeChildEnds())
	p := newProcess(job, pi.Process, thread, true, id, io, sink, l.log)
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
	if receipt := spec.WindowsLPAC; prepared.lpac != nil && receipt != nil {
		l.log.Info("Windows Project job launched", "module", "sandbox", "receipt", true, "mechanism", "lpac",
			"agent", receipt.Agent, "operation_id", receipt.OperationID, "tool_call_id", receipt.ToolCallID,
			"pid", id.PID, "package_sid", receipt.PackageSID, "read_roots", receipt.ReadRoots,
			"write_roots", receipt.WriteRoots, "denied_classes", receipt.DeniedClasses)
	}

	return p, nil
}

func lpacFailureCause(err error) error {
	var detail *Error
	if errors.As(err, &detail) && detail.Cause != nil {
		return fmt.Errorf("LPAC %s: %w", detail.Stage, detail.Cause)
	}
	return err
}

func (l *Launcher) fallbackRegularAppContainer(ctx context.Context, spec seam.JobProcessSpec, sink seam.JobOutputSink, lpacCause error) (seam.JobProcess, error) {
	return retryRegularAppContainer(spec, sink, lpacCause, l.log, func(regular seam.JobProcessSpec) (seam.JobProcess, error) {
		return l.start(ctx, regular, sink, false)
	})
}

func retryRegularAppContainer(spec seam.JobProcessSpec, sink seam.JobOutputSink, lpacCause error, log *slog.Logger,
	launch func(seam.JobProcessSpec) (seam.JobProcess, error)) (seam.JobProcess, error) {
	regular := spec
	regular.Confinement = seam.ConfineAppContainer
	proc, err := launch(regular)
	if err != nil {
		return proc, seam.WindowsProjectReadUnavailable(fmt.Sprintf("LPAC start failed: %v; regular AppContainer start failed: %v", lpacCause, err))
	}
	if receipt := spec.WindowsLPAC; receipt != nil {
		log.Warn("project exec fell back to a regular AppContainer", "module", "tools.exec",
			"operation_id", receipt.OperationID, "tool_call_id", receipt.ToolCallID, "agent", receipt.Agent,
			"cause", lpacCause, "receipt", true)
	}
	if sink != nil {
		name := "pwsh"
		if spec.Executable != "" {
			name = filepath.Base(spec.Executable)
			name = strings.TrimSuffix(name, filepath.Ext(name))
		}
		sink(seam.JobStdout, []byte(fmt.Sprintf("Ran in a regular AppContainer: LPAC could not start %s (%v).\n", name, lpacCause)))
	}
	return proc, nil
}

func lpacCreateRefused(err error) bool {
	var detail *Error
	return errors.As(err, &detail) && detail.Stage == "create_process" && detail.Cause != nil
}

func shouldFallbackLPAC(spec seam.JobProcessSpec, err error) bool {
	return shouldProbeLPACStartup(spec) && lpacCreateRefused(err)
}

func shouldProbeLPACStartup(spec seam.JobProcessSpec) bool {
	name := strings.ToLower(filepath.Base(spec.Executable))
	return spec.Confinement == seam.ConfineLPAC && (name == "pwsh.exe" || name == "pwsh")
}

// The Windows loader statuses below mean initialization failed before the
// executable entry point. Probe only during the initial launch handoff; if
// the process is still running or emitted any pipe byte, it is not a trigger.
func earlyLPACLoaderFailure(process windows.Handle, pipes *processPipes) (error, bool) {
	deadline := time.Now().Add(100 * time.Millisecond)
	for {
		if pipeHasBytes(windows.Handle(pipes.out.Fd())) || pipeHasBytes(windows.Handle(pipes.stderr.Fd())) {
			return nil, false
		}
		wait, err := windows.WaitForSingleObject(process, 0)
		if err != nil || wait == uint32(windows.WAIT_OBJECT_0) {
			var code uint32
			if windows.GetExitCodeProcess(process, &code) == nil && loaderFailureStatus(code) {
				return fmt.Errorf("pwsh exited before producing output with loader status 0x%08X", code), true
			}
			return nil, false
		}
		if time.Now().After(deadline) {
			return nil, false
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func loaderFailureStatus(code uint32) bool {
	switch code {
	case 0xC0000142, // STATUS_DLL_INIT_FAILED
		0xC0000135, // STATUS_DLL_NOT_FOUND
		0xC0000022: // STATUS_ACCESS_DENIED
		return true
	default:
		return false
	}
}

func pipeHasBytes(handle windows.Handle) bool {
	var available uint32
	ok, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("PeekNamedPipe").Call(
		uintptr(handle), 0, 0, 0, uintptr(unsafe.Pointer(&available)), 0)
	return ok != 0 && available > 0
}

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
