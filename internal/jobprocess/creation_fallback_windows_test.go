//go:build windows

package jobprocess

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/sys/windows"
)

// CreateProcess refuses a creation-time job list with ERROR_ACCESS_DENIED for
// an App Execution Alias such as a Microsoft Store pwsh, the default shell on
// many machines. The fallback creates the child suspended and assigns it to a
// new job, so the child is in a job before its first instruction and runs only
// there; a child its job refuses is terminated before it runs. A job handle
// without assign access is refused the same way at creation, which drives the
// same decision with a harmless child.
func TestJobListRefusalFallbackKeepsChildInsideJob(t *testing.T) {
	t.Run("refused job list runs the child inside a new job", func(t *testing.T) {
		job, pipes := creationFixture(t)
		defer windows.CloseHandle(job)
		held := queryOnlyJob(t, job)
		refused := held
		owned := false
		defer func() {
			if !owned && held != refused {
				windows.TerminateJobObject(held, 1)
				windows.CloseHandle(held)
			}
		}()
		prepared, err := prepareSpec(jobListHelperSpec(t, "exit"))
		if err != nil {
			t.Fatal(err)
		}
		pi, contained, err := createContainedProcess(context.Background(), prepared, 0, &held, pipes)
		if err != nil {
			windows.CloseHandle(refused)
			t.Fatalf("fallback creation: %v (%v)", err, errors.Unwrap(err))
		}
		if contained.path != containmentSuspendedAssign || contained.refusal != windows.ERROR_ACCESS_DENIED || contained.refusedJobCloseErr != nil {
			t.Fatalf("fallback reported containment %+v", contained)
		}
		if held == refused {
			t.Fatal("fallback kept the job whose creation-time list was refused")
		}
		if !inExactJob(t, pi.Process, held) || inExactJob(t, pi.Process, job) {
			t.Fatal("fallback child is not in exactly the new job before its first instruction")
		}
		if wait, err := windows.WaitForSingleObject(pi.Process, 0); err != nil || wait != uint32(windows.WAIT_TIMEOUT) {
			t.Fatalf("fallback child is not suspended: wait=%d err=%v", wait, err)
		}
		if counts := jobAccounting(t, held); counts.TotalProcesses != 1 || counts.ActiveProcesses != 1 {
			t.Fatalf("new job before resume: total=%d active=%d, want 1 and 1", counts.TotalProcesses, counts.ActiveProcesses)
		}
		// Run it as Start does and observe it through the job it was assigned to.
		if _, err := windows.ResumeThread(pi.Thread); err != nil {
			windows.CloseHandle(pi.Thread)
			windows.CloseHandle(pi.Process)
			t.Fatal(err)
		}
		windows.CloseHandle(pi.Thread)
		if err := pipes.closeChildEnds(); err != nil {
			t.Fatal(err)
		}
		var mu sync.Mutex
		output := map[seam.JobOutputSource]string{}
		sink := func(source seam.JobOutputSource, bytes []byte) {
			mu.Lock()
			output[source] += string(bytes)
			mu.Unlock()
		}
		p := newProcess(held, pi.Process, 0, true, seam.HostProcessIdentity{PID: pi.ProcessId}, pipes, sink, NewWithLogger(nil).log, nil)
		owned = true
		t.Cleanup(func() {
			if err := p.Close(); err != nil {
				t.Errorf("fallback child cleanup: %v (%v)", err, errors.Unwrap(err))
			}
		})
		exit := waitJobListFixture(t, p)
		if exit.RootExitCode == nil || *exit.RootExitCode != 23 || !exit.OutputDrainComplete {
			t.Fatalf("fallback child exit evidence: %+v", exit)
		}
		mu.Lock()
		stdout, stderr := strings.TrimSpace(output[seam.JobStdout]), strings.TrimSpace(output[seam.JobStderr])
		mu.Unlock()
		if stdout != "owned-stdout" || stderr != "owned-stderr" {
			t.Fatalf("fallback child output: stdout=%q stderr=%q", stdout, stderr)
		}
		// The total counts every process that was ever in the job, so it holds
		// the child plus anything Windows started in the job on its behalf.
		counts := jobAccounting(t, held)
		if counts.TotalProcesses < 1 || counts.ActiveProcesses != 0 || counts.TerminatedProcesses != 0 {
			t.Fatalf("new job after natural end: total=%d active=%d terminated=%d", counts.TotalProcesses, counts.ActiveProcesses, counts.TerminatedProcesses)
		}
		t.Logf("pid=%d containment=%s refusal=%d new_job=true member_before_first_instruction=true exit=23 output_drained=true job_total_processes=%d",
			pi.ProcessId, contained.path, uint32(contained.refusal), counts.TotalProcesses)
	})

	t.Run("a child its job refuses never runs", func(t *testing.T) {
		job, pipes := creationFixture(t)
		defer windows.CloseHandle(job)
		refusing := queryOnlyJob(t, job)
		defer windows.CloseHandle(refusing)
		marker := filepath.Join(t.TempDir(), "ran")
		spec := jobListHelperSpec(t, "marker")
		spec.Env = append(spec.Env, "GORMLIN_JOB_LIST_MARKER="+marker)
		prepared, err := prepareSpec(spec)
		if err != nil {
			t.Fatal(err)
		}
		pi, err := assignSuspended(context.Background(), prepared, 0, refusing, pipes)
		var detail *Error
		if !errors.As(err, &detail) || detail.Stage != "creation_containment" || !errors.Is(err, windows.ERROR_ACCESS_DENIED) || pi.Process != 0 || pi.Thread != 0 {
			t.Fatalf("refused assignment returned owner=%+v error=%v (%v)", pi, err, errors.Unwrap(err))
		}
		if _, statErr := os.Stat(marker); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("a child its job refused ran: marker stat %v", statErr)
		}
		if counts := jobAccounting(t, job); counts.TotalProcesses != 0 {
			t.Fatalf("refused child counted in the job: total=%d", counts.TotalProcesses)
		}
		t.Logf("assignment_refused=true child_terminated_before_running=true error=%q", err.Error())
	})
}

// queryOnlyJob returns a second handle to job that may query it but not
// assign a process to it.
func queryOnlyJob(t *testing.T, job windows.Handle) windows.Handle {
	t.Helper()
	const jobObjectQuery = 0x0004 // Windows SDK winnt.h JOB_OBJECT_QUERY
	var handle windows.Handle
	current := windows.CurrentProcess()
	if err := windows.DuplicateHandle(current, job, current, &handle, jobObjectQuery, false, 0); err != nil {
		t.Fatal(err)
	}
	return handle
}

func jobAccounting(t *testing.T, job windows.Handle) accounting {
	t.Helper()
	var counts accounting
	if err := windows.QueryInformationJobObject(job, windows.JobObjectBasicAccountingInformation, uintptr(unsafe.Pointer(&counts)), uint32(unsafe.Sizeof(counts)), nil); err != nil {
		t.Fatal(err)
	}
	return counts
}
