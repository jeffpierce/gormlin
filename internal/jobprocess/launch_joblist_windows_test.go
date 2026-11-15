//go:build windows

package jobprocess

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/sys/windows"
)

func TestLaunchJobListRetainsDescendantsAndSibling(t *testing.T) {
	l := NewWithLogger(nil)
	ctx, cancelLaunch := context.WithCancel(context.Background())
	defer cancelLaunch()
	spec := jobListHelperSpec(t, "root")
	spec.TempDir = t.TempDir()
	released := false
	spec.Release = func() { released = true }
	root := startJobListFixture(t, l, ctx, spec, nil)
	sibling := startJobListFixture(t, l, context.Background(), jobListHelperSpec(t, "leaf"), nil)
	cancelLaunch()
	if !inExactJob(t, root.root, root.job) || inExactJob(t, sibling.root, root.job) {
		t.Fatal("owned root/sibling membership mismatch")
	}
	deadline := time.Now().Add(3 * time.Second)
	var counts accounting
	for {
		exited, code, observed, err := root.snapshot()
		if err != nil {
			t.Fatal(err)
		}
		counts = observed
		if exited {
			if code != 0 || counts.ActiveProcesses == 0 {
				t.Fatalf("root exit did not preserve live descendant: code=%d active=%d", code, counts.ActiveProcesses)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("owned fixture root did not exit")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Longer than the drain deadline: root exit alone must never start it.
	waitCtx, stopWait := context.WithTimeout(context.Background(), seam.JobPipeDrainTimeout+100*time.Millisecond)
	defer stopWait()
	if _, err := root.Wait(waitCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("root exit incorrectly completed group wait: %v", err)
	}
	if released {
		t.Fatal("launcher released authority-owned launch resources")
	}
	if _, err := os.Stat(spec.TempDir); err != nil {
		t.Fatalf("launch temp disappeared before group end: %v", err)
	}
	_, _, counts, err := root.snapshot()
	if err != nil || counts.ActiveProcesses == 0 {
		t.Fatalf("wait cancellation changed descendant lifetime: active=%d err=%v", counts.ActiveProcesses, err)
	}
	t.Logf("root_pid=%d root_exited=true active_after_wait_cancel=%d temp_retained=true sibling_pid=%d", root.id.PID, counts.ActiveProcesses, sibling.id.PID)
	if err := root.Terminate(context.Background()); err != nil {
		t.Fatal(err)
	}
	exit := waitJobListFixture(t, root)
	if exit.RootExitCode == nil || *exit.RootExitCode != 0 {
		t.Fatalf("descendant termination rewrote natural root status: %+v", exit)
	}
	if wait, err := windows.WaitForSingleObject(sibling.root, 0); err != nil || wait != uint32(windows.WAIT_TIMEOUT) {
		t.Fatalf("unrelated owned sibling stopped: wait=%d err=%v", wait, err)
	}
	t.Logf("root_pid=%d group_empty=true root_exit=0 sibling_still_alive=true", root.id.PID)
}

func TestLaunchJobListExitAndOutput(t *testing.T) {
	var mu sync.Mutex
	output := map[seam.JobOutputSource]string{}
	sink := func(source seam.JobOutputSource, bytes []byte) {
		mu.Lock()
		output[source] += string(bytes)
		mu.Unlock()
	}
	p := startJobListFixture(t, NewWithLogger(nil), context.Background(), jobListHelperSpec(t, "exit"), sink)
	exit := waitJobListFixture(t, p)
	if exit.RootExitCode == nil || *exit.RootExitCode != 23 || !exit.OutputDrainComplete {
		t.Fatalf("exit/output evidence lost: %+v", exit)
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.TrimSpace(output[seam.JobStdout]) != "owned-stdout" || strings.TrimSpace(output[seam.JobStderr]) != "owned-stderr" {
		t.Fatalf("stdout/stderr cross-wired: %v", output)
	}
	t.Logf("pid=%d root_exit=23 group_empty=true output_drain_complete=true distinct_stdout_stderr=true", p.id.PID)
}

func startJobListFixture(t *testing.T, l *Launcher, ctx context.Context, spec seam.JobProcessSpec, sink seam.JobOutputSink) *process {
	t.Helper()
	owned, err := l.Start(ctx, spec, sink)
	if owned != nil {
		t.Cleanup(func() {
			if err := owned.Close(); err != nil {
				t.Errorf("owned fixture cleanup: %v (%v)", err, errors.Unwrap(err))
			}
		})
	}
	if err != nil {
		t.Fatalf("launch: %v (%v)", err, errors.Unwrap(err))
	}
	return owned.(*process)
}

func waitJobListFixture(t *testing.T, p *process) seam.JobProcessExit {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	exit, err := p.Wait(ctx)
	if err != nil || !exit.RootExited || !exit.GroupEmpty {
		t.Fatalf("owned fixture incomplete: exit=%+v error=%v", exit, err)
	}
	return exit
}
