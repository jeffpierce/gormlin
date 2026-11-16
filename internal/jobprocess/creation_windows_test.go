//go:build windows

package jobprocess

import (
	"context"
	"errors"
	"testing"
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/sandbox"
	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/sys/windows"
)

func TestCreationJobListSuspendedMembership(t *testing.T) {
	for _, confinement := range []seam.ChildConfinement{"", seam.ConfineRestrictedToken, seam.ConfineLowIntegrity} {
		name := string(confinement)
		if name == "" {
			name = "ordinary"
		}
		t.Run(name, func(t *testing.T) {
			job, pipes := creationFixture(t)
			defer func() {
				if job != 0 {
					windows.CloseHandle(job)
				}
			}()
			var token windows.Token
			if confinement != "" {
				var err error
				token, err = sandbox.ChildToken(confinement)
				if err != nil {
					t.Fatal(err)
				}
				defer token.Close()
			}
			prepared, err := prepareSpec(jobListHelperSpec(t, "leaf"))
			if err != nil {
				t.Fatal(err)
			}
			pi, contained, err := createContainedProcess(context.Background(), prepared, token, &job, pipes)
			if err != nil {
				t.Fatalf("native creation: %v (%v)", err, errors.Unwrap(err))
			}
			// An ordinary executable joins at creation; the fallback is never its path.
			if contained.path != containmentJobList || contained.refusal != 0 {
				t.Fatalf("ordinary child took containment %+v, want %s", contained, containmentJobList)
			}
			defer windows.CloseHandle(pi.Process)
			defer windows.CloseHandle(pi.Thread)
			defer func() {
				if job != 0 {
					windows.TerminateJobObject(job, 1)
				}
				// A failed kill-on-close assertion must not abandon a suspended
				// fixture. This fallback owns the exact creation handle only.
				if wait, _ := windows.WaitForSingleObject(pi.Process, 3000); wait != windows.WAIT_OBJECT_0 {
					windows.TerminateProcess(pi.Process, 1)
					if wait, err := windows.WaitForSingleObject(pi.Process, 3000); err != nil || wait != windows.WAIT_OBJECT_0 {
						t.Errorf("fixture root cleanup unconfirmed: wait=%d error=%v", wait, err)
					}
				}
			}()
			if !inExactJob(t, pi.Process, job) {
				t.Fatal("root is not a member before initial-thread resume")
			}
			var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
			if err := windows.QueryInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)), nil); err != nil {
				t.Fatal(err)
			}
			if limits.BasicLimitInformation.LimitFlags != windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE {
				t.Fatalf("unexpected limits: %#x", limits.BasicLimitInformation.LimitFlags)
			}
			var flags uint32
			r, _, err := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetHandleInformation").Call(uintptr(job), uintptr(unsafe.Pointer(&flags)))
			if r == 0 || flags&windows.HANDLE_FLAG_INHERIT != 0 {
				t.Fatalf("job owner inheritance: flags=%#x error=%v", flags, err)
			}
			if wait, err := windows.WaitForSingleObject(pi.Process, 0); err != nil || wait != uint32(windows.WAIT_TIMEOUT) {
				t.Fatalf("suspended root already exited: wait=%d err=%v", wait, err)
			}
			t.Logf("pid=%d token=%s exact_job_member_before_resume=true limits=%d inheritable=false", pi.ProcessId, name, limits.BasicLimitInformation.LimitFlags)
			// Deliberately close the sole job owner while its root is suspended.
			// No resume/assignment or numeric-PID termination can hide this gap.
			if err := windows.CloseHandle(job); err != nil {
				t.Fatal(err)
			}
			job = 0
			if wait, err := windows.WaitForSingleObject(pi.Process, 3000); err != nil || wait != windows.WAIT_OBJECT_0 {
				t.Fatalf("kill-on-close did not signal suspended root: wait=%d err=%v", wait, err)
			}
			t.Logf("pid=%d suspended_root_signaled_after_last_job_close=true", pi.ProcessId)
		})
	}
}

func TestCreationJobListRejectsWithoutFallback(t *testing.T) {
	job, pipes := creationFixture(t)
	defer windows.CloseHandle(job)
	prepared, err := prepareSpec(jobListHelperSpec(t, "exit"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	pi, _, err := createContainedProcess(ctx, prepared, 0, &job, pipes)
	if !errors.Is(err, context.Canceled) || pi.Process != 0 || pi.Thread != 0 {
		t.Fatalf("canceled native creation returned owner=%+v error=%v", pi, err)
	}
	// A null job handle cannot contain the child. Any refusal other than the
	// App Execution Alias denial returns unchanged: no retry without JOB_LIST.
	var null windows.Handle
	pi, contained, err := createContainedProcess(context.Background(), prepared, 0, &null, pipes)
	if err == nil || pi.Process != 0 || pi.Thread != 0 {
		t.Fatalf("invalid JOB_LIST returned owner=%+v error=%v", pi, err)
	}
	if contained.path != containmentJobList || contained.refusal != 0 || null != 0 {
		t.Fatalf("invalid JOB_LIST took the fallback: %+v job=%#x error=%v", contained, null, err)
	}
	t.Logf("invalid_job_list_refused=true error=%v native_cause=%v", err, errors.Unwrap(err))
}

func creationFixture(t *testing.T) (windows.Handle, *processPipes) {
	t.Helper()
	job, err := createJob()
	if err != nil {
		t.Fatal(err)
	}
	pipes, err := createPipes()
	if err != nil {
		windows.CloseHandle(job)
		t.Fatal(err)
	}
	t.Cleanup(func() { pipes.closeChildEnds(); pipes.closeReaders() })
	return job, pipes
}

func inExactJob(t *testing.T, process, job windows.Handle) bool {
	t.Helper()
	var member int32
	r, _, err := windows.NewLazySystemDLL("kernel32.dll").NewProc("IsProcessInJob").Call(uintptr(process), uintptr(job), uintptr(unsafe.Pointer(&member)))
	if r == 0 {
		t.Fatal(err)
	}
	return member != 0
}
