//go:build windows

package jobprocess

import (
	"context"
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
)

// How a child joined its job, as the creation log names it.
const (
	containmentJobList         = "creation_job_list"
	containmentSuspendedAssign = "suspended_job_assign"
	// A suspended child is terminated by the kernel at once; this bounds the
	// confirmation so a stuck termination is reported instead of waited on.
	discardWaitMillis = 5000
)

// containment records the path a launch took into its job and why.
type containment struct {
	path               string
	refusal            windows.Errno // the creation-time job list refusal that chose the path
	refusedJobCloseErr error         // closing the job the refused attempt used
	alias              bool          // an App Execution Alias, never given the job list
	environment        bool          // a Project command, whose job list Windows would ignore
	desktopPolicy      uint32        // the root's desktop-app policy (rootDesktopPolicy)
}

// reason states the path's rule; the log message states whether it succeeded.
func (c containment) reason() string {
	if c.alias {
		return "packaged app alias: created suspended and assigned before its first instruction, so the app's session-wide desktop-app environment is not nested in this job"
	}
	if c.environment {
		return "Project command: created suspended and assigned before its first instruction, because Windows ignores the job list in a process security environment"
	}
	if c.path == containmentSuspendedAssign {
		return "creation-time job list refused; the child is created suspended and assigned to a new job before its first instruction"
	}
	return "the job is set at creation"
}

// logFields names the path, the reason, the executable and the refusal code.
func (c containment) logFields(executable string) []any {
	fields := []any{"executable", executable, "containment", c.path, "containment_reason", c.reason()}
	if c.refusal != 0 {
		fields = append(fields, "creation_refusal_code", uint32(c.refusal), "creation_refusal", c.refusal.Error())
	}
	if c.refusedJobCloseErr != nil {
		fields = append(fields, "refused_job_close_error", c.refusedJobCloseErr.Error())
	}
	return append(fields, desktopPolicyFields(c.desktopPolicy)...)
}

// createInNewJob answers a refused creation-time job list. The refused
// attempt leaves its job having held a process, and Windows then refuses to
// assign the packaged child to that job, so the child goes into a new job
// with the same limits, which replaces *job.
func createInNewJob(ctx context.Context, prepared preparedSpec, token windows.Token, job *windows.Handle, pipes *processPipes) (windows.ProcessInformation, containment, error) {
	c := containment{path: containmentSuspendedAssign, refusal: windows.ERROR_ACCESS_DENIED}
	fresh, err := createJob()
	if err != nil {
		return windows.ProcessInformation{}, c, err
	}
	pi, err := assignSuspended(ctx, prepared, token, fresh, pipes)
	if err != nil {
		return pi, c, errors.Join(err, closeNative("refused_job_close", fresh))
	}
	refused := *job
	*job = fresh
	// The child is already contained; the replaced job holds nothing of it, so
	// a failed close is reported with the launch instead of failing it.
	c.refusedJobCloseErr = closeNative("refused_job_close", refused)
	return pi, c, nil
}

// assignSuspended creates the child suspended without a job list and assigns
// it to job before it runs. If the job refuses it, the child is terminated
// while suspended and the launch fails with the assignment's cause.
func assignSuspended(ctx context.Context, prepared preparedSpec, token windows.Token, job windows.Handle, pipes *processPipes) (windows.ProcessInformation, error) {
	pi, err := createSuspendedProcess(ctx, prepared, token, job, pipes, false)
	if err != nil {
		return windows.ProcessInformation{}, err
	}
	if err = windows.AssignProcessToJobObject(job, pi.Process); err != nil {
		cause := err
		if discardErr := discardSuspended(pi); discardErr != nil {
			cause = errors.Join(err, discardErr)
		}
		return windows.ProcessInformation{}, failure("creation_containment", cause)
	}
	return pi, nil
}

// discardSuspended terminates a suspended child that never joined its job,
// confirms that it ended, and releases both creation handles.
func discardSuspended(pi windows.ProcessInformation) error {
	err := windows.TerminateProcess(pi.Process, 1)
	if err == nil {
		wait, waitErr := windows.WaitForSingleObject(pi.Process, discardWaitMillis)
		switch {
		case waitErr != nil:
			err = fmt.Errorf("waiting for the unassigned child to end: %w", waitErr)
		case wait != windows.WAIT_OBJECT_0:
			err = fmt.Errorf("unassigned child pid %d did not end within %d ms of termination", pi.ProcessId, discardWaitMillis)
		}
	} else {
		err = fmt.Errorf("terminating the unassigned child pid %d: %w", pi.ProcessId, err)
	}
	return errors.Join(err, windows.CloseHandle(pi.Thread), windows.CloseHandle(pi.Process))
}
