package dagcontrol

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// gormlin_bugs:632: Close returned while the cancellation sweep's recordStop was
// still writing the run file, so the write could land after the test's TempDir
// cleanup began ("unlinkat ...\jobs\dag: The directory is not empty" on Windows).
// Observed on main at 36b5d834d: "DAG cancel response recorded" was logged after Close
// returned in most of these rounds. Close now waits for that work.
func TestCloseWaitsForCancelSweepWrites(t *testing.T) {
	for round := 0; round < 10; round++ {
		f := newCancelRouteFixture(t)
		operation := seam.NewOpaqueID()
		invocation := &seam.WorkInvocation{WorkOriginID: f.workOrigin, Sequence: 7, Accepted: seam.Accepted{Envelope: seam.Envelope{OperationID: operation}}}
		workStop := &seam.WorkOperatorStopReceipt{WorkOriginID: f.workOrigin, LatestOperationID: "other-operation", InvocationSequence: 99}
		f.control(t, seam.WorkerRosterStopReply{Disposition: "cancel_requested", Invocation: invocation, WorkStop: workStop}, seam.CancelledBeforeStart)
		f.service.Close()
		f.logs.mu.Lock()
		closedAt := f.logs.buf.Len()
		f.logs.mu.Unlock()
		time.Sleep(100 * time.Millisecond)
		f.logs.mu.Lock()
		late := f.logs.buf.String()[closedAt:]
		f.logs.mu.Unlock()
		if late != "" {
			t.Fatalf("round %d: the service wrote after Close returned:\n%s", round, late)
		}
	}
}

// cancelAcrossClose is Dot's channel-gated reproducer from the pass-1 review of
// PR 52: a Cancel pauses once it has qualified, Close is called, and the Cancel
// is released. It reports what Close and the Cancel did and the control's unit
// event.
type cancelAcrossCloseResult struct {
	closeWaited  bool // Close had not returned while the Cancel was paused
	controlFirst bool // the Cancel returned before Close did
	lateRunWrite bool // the run file changed after Close returned
	out          seam.DAGMutation
	err          error
	receipt      string // the dag.control unit event
	log          string
}

func cancelAcrossClose(t *testing.T) cancelAcrossCloseResult {
	t.Helper()
	f := newCancelRouteFixture(t)
	runFile := filepath.Join(f.root, "jobs", "dag", string(f.runID)+".json")
	paused, release := make(chan struct{}), make(chan struct{})
	f.service.testAfterQualified = func() { close(paused); <-release }
	type answer struct {
		out seam.DAGMutation
		err error
	}
	answered := make(chan answer, 1)
	go func() {
		out, err := f.service.ControlDAG(context.Background(), seam.DAGTaskCommand{Endpoint: f.endpoint, CommandID: seam.NewOpaqueID(),
			Action: seam.DAGActionCancel, RunID: f.runID, TaskID: f.taskID})
		answered <- answer{out, err}
	}()
	select {
	case <-paused:
	case <-time.After(10 * time.Second):
		t.Fatal("the Cancel never qualified")
	}
	closed := make(chan struct{})
	go func() { f.service.Close(); close(closed) }()
	var r cancelAcrossCloseResult
	select {
	case <-closed:
	case <-time.After(200 * time.Millisecond):
		r.closeWaited = true
	}
	var atClose []byte
	if !r.closeWaited {
		atClose, _ = os.ReadFile(runFile) // Close already returned: this is the file it left
	}
	close(release)
	var got answer
	select {
	case got = <-answered:
	case <-time.After(10 * time.Second):
		t.Fatal("the released Cancel never returned")
	}
	select {
	case <-closed:
		r.controlFirst = r.closeWaited // Close was still waiting when the Cancel returned
	case <-time.After(10 * time.Second):
		t.Fatal("Close never returned after the Cancel was released")
	}
	if r.closeWaited {
		atClose, _ = os.ReadFile(runFile)
		time.Sleep(100 * time.Millisecond) // anything still running after Close lands in here
	}
	after, _ := os.ReadFile(runFile)
	r.lateRunWrite = !bytes.Equal(atClose, after)
	r.out, r.err = got.out, got.err
	f.logs.mu.Lock()
	r.log = f.logs.buf.String()
	f.logs.mu.Unlock()
	for _, line := range strings.Split(r.log, "\n") {
		if strings.Contains(line, "unit_kind="+unitDAGControl) || strings.Contains(line, "kind="+unitDAGControl) {
			r.receipt = line
		}
	}
	if r.receipt == "" {
		t.Fatalf("no %s unit event:\n%s", unitDAGControl, r.log)
	}
	return r
}

// Dot, PR 52 pass 1, finding 1: Close returned while a qualified Cancel was
// paused, and the released Cancel then rewrote the run file and answered
// cancel_requested. Close now waits for a control from before it qualifies
// until its fence is settled, so the write lands before Close returns.
func TestCloseWaitsForAControlPastQualification(t *testing.T) {
	r := cancelAcrossClose(t)
	if !r.closeWaited {
		t.Fatal("Close returned while a qualified Cancel was still running")
	}
	if !r.controlFirst {
		t.Fatal("Close returned before the Cancel it waited for")
	}
	if r.lateRunWrite {
		t.Fatalf("the run file was written after Close returned (cancel answered %+v, %v)", r.out, r.err)
	}
	if r.err != nil || r.out.Disposition != "cancel_requested" || !strings.Contains(r.receipt, "fence=saved") {
		t.Fatalf("the drained Cancel should save its fence: out=%+v err=%v\n%s", r.out, r.err, r.receipt)
	}
}

// Dot, PR 52 pass 1, finding 2: a Cancel whose stop the closing Service refused
// started no stop, and its receipt said child_delivery=already_in_flight though
// no child had been asked by anyone. It now says deferred, with the count.
func TestDeferredStopIsNotReportedAsInFlight(t *testing.T) {
	r := cancelAcrossClose(t)
	if strings.Contains(r.receipt, "child_delivery=already_in_flight") {
		t.Fatalf("a stop deferred by Close is reported as already in flight:\n%s", r.receipt)
	}
	for _, want := range []string{"child_delivery=deferred", "stops_deferred=1"} {
		if !strings.Contains(r.receipt, want) {
			t.Fatalf("receipt lacks %s:\n%s", want, r.receipt)
		}
	}
}

// Dot, PR 52 pass 1, finding 3: the deferral was a separate DEBUG line that
// called the cancel saved before the fence write. It is now on the control's
// INFO receipt, written after the fence outcome is known, and the DEBUG line
// is gone for this path (the sweep keeps its own, for a cancel already saved).
func TestDeferredStopIsOnTheInfoReceiptAfterTheFence(t *testing.T) {
	r := cancelAcrossClose(t)
	if strings.Contains(r.log, "via=act_first") || strings.Contains(r.log, `msg="DAG stop not started while the service closes"`) {
		t.Fatalf("the act-first deferral still logs its own line:\n%s", r.log)
	}
	for _, want := range []string{"level=INFO", "fence=saved", "deferred_by=service_closing", `deferred_effect="the saved cancel is delivered by the sweep at the next start"`} {
		if !strings.Contains(r.receipt, want) {
			t.Fatalf("receipt lacks %s:\n%s", want, r.receipt)
		}
	}
}
