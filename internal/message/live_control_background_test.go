package message

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A running foreground exec with a one-second limit is moved to the
// background by the person's Detach before that limit. The waiting tool call
// returns at once saying the command now has no time limit; a Stop of the turn
// ends the turn only; the command is still running well after its limit would
// have fired; and when it ends its result is queued for the conversation once.
func TestRunInBackgroundDetachesWaitingExecAndDeliversOnce(t *testing.T) {
	r := newBackgroundRig(t)
	r.startExec(1)
	queried := r.waitingCommand()
	select {
	case early := <-r.returned:
		t.Fatalf("the tool call returned before the move: %s", early.Content)
	default:
	}

	// The person presses Run in background, before the one-second limit.
	waiter := queried.ForegroundWaiters[0]
	moved, err := r.a.ControlLive(context.Background(), seam.LiveControlBegin{CommandID: "move-1", Actor: r.actor, Target: seam.LiveControlTarget{OperationID: "op-1"}, Action: seam.LiveControlDetach, WaiterID: waiter.WaiterID})
	if err != nil || moved.Result == nil || moved.Result.State != seam.LiveControlDetached || moved.Result.Disposition != seam.LiveDispositionActed {
		t.Fatalf("Run in background was not applied before the limit (%s after start): %+v, %v", time.Since(r.started), moved.Result, err)
	}
	result, wire := r.toolResult(10 * time.Second)
	notice, _ := wire["notice"].(string)
	if result.IsError || wire["waiter_state"] != "transferred" || wire["status"] != "in_progress" || !strings.Contains(notice, "moved to the background") ||
		!strings.Contains(notice, string(waiter.JobID)) || !strings.Contains(notice, "no time limit") || strings.Contains(notice, "stops at its time limit") {
		t.Fatalf("the model was not told the command runs on in the background with no limit: %s", result.Content)
	}
	t.Logf("model-facing notice: %s", notice)

	// A second press finds the command already in the background: a success, not a refusal.
	again, err := r.a.ControlLive(context.Background(), seam.LiveControlBegin{CommandID: "move-2", Actor: r.actor, Target: seam.LiveControlTarget{OperationID: "op-1"}, Action: seam.LiveControlDetach, JobID: waiter.JobID})
	if err != nil || again.Result == nil || again.Result.Disposition != seam.LiveDispositionAlreadyBackground || again.State != seam.LiveControlAlreadyDone {
		t.Fatalf("a repeated move was not already_background: %+v, %v", again.Result, err)
	}

	// A later Stop of the turn ends the turn only, by operation id alone.
	stopped, err := r.a.ControlLive(context.Background(), seam.LiveControlBegin{CommandID: "stop-1", Actor: r.actor, Target: seam.LiveControlTarget{OperationID: "op-1"}, Action: seam.LiveControlStop})
	if err != nil || stopped.Result == nil || !stopped.Result.LocalCancellationRequested || stopped.Result.Disposition != seam.LiveDispositionActed || r.turnCtx.Err() == nil {
		t.Fatalf("Stop did not end the turn: %+v, %v", stopped.Result, err)
	}
	// A second Stop while the first is open is a no-op success.
	repeat, err := r.a.ControlLive(context.Background(), seam.LiveControlBegin{CommandID: "stop-2", Actor: r.actor, Target: seam.LiveControlTarget{OperationID: "op-1"}, Action: seam.LiveControlStop})
	if err != nil || repeat.Result == nil || repeat.Result.Disposition != seam.LiveDispositionAlreadyStopping || repeat.Result.LocalCancellationRequested {
		t.Fatalf("a repeated Stop was not already_stopping: %+v, %v", repeat.Result, err)
	}

	// Well past the moment the one-second limit would have fired.
	limit := r.status(waiter.JobTarget).Waiter.ExecutionDeadline
	time.Sleep(time.Until(limit.Add(600 * time.Millisecond)))
	status := r.status(waiter.JobTarget)
	if status.Job.State == seam.JobTerminal || status.Job.CancelRequested || status.Waiter == nil || status.Waiter.State != seam.JobWaiterTransferred || status.Waiter.FenceReason != "" {
		t.Fatalf("the moved command did not outlive its old limit and the Stop: %+v %+v", status.Job, status.Waiter)
	}
	if !strings.Contains(r.logs.String(), "foreground execution deadline ended") || strings.Contains(r.logs.String(), "cause=execution_deadline") {
		t.Fatal("the move did not end the execution deadline")
	}
	if pending, err := r.store.PendingJobResults(context.Background(), 10); err != nil || len(pending) != 0 {
		t.Fatalf("a result was queued before the command ended: %d, %v", len(pending), err)
	}

	// The command ends; its result is queued for the parent conversation once.
	if err := os.WriteFile(r.release, []byte("go"), 0o600); err != nil {
		t.Fatal(err)
	}
	var pending []seam.JobResultOutboxRecord
	waitFor(t, "the result queued for the conversation", func() bool {
		pending, err = r.store.PendingJobResults(context.Background(), 10)
		return err == nil && len(pending) > 0
	})
	if len(pending) != 1 || pending[0].Result.Source != waiter.JobTarget || pending[0].Result.Outcome != seam.JobSucceeded || pending[0].Result.Parent.Conversation.ConversationID != "conv-1" {
		t.Fatalf("result delivery = %+v", pending)
	}
	if out := r.output(waiter.JobTarget); !strings.Contains(out, "background-move-finished") {
		t.Fatalf("the command's own output is not retained: %q", out)
	}
	if _, err := r.store.RecordJobResultDelivery(context.Background(), pending[0].ResultID, pending[0].Revision, seam.JobResultDelivery{State: seam.JobResultEnrolled, Publication: enrolledPublication(pending[0].ResultID)}); err != nil {
		t.Fatal(err)
	}
	if again, err := r.store.PendingJobResults(context.Background(), 10); err != nil || len(again) != 0 {
		t.Fatalf("the published result was offered again: %d, %v", len(again), err)
	}
	r.finish()
	if logs := r.logs.String(); !strings.Contains(logs, "foreground command background move") || !strings.Contains(logs, "tool_call_id=call-1") || !strings.Contains(logs, "outcome=detached") {
		t.Fatal("the background move receipt does not tie the action to its tool call and outcome")
	}
}

// A foreground exec that is not moved still stops at its limit, as before.
func TestUnmovedForegroundExecStillStopsAtItsLimit(t *testing.T) {
	r := newBackgroundRig(t)
	r.startExec(1)
	queried := r.waitingCommand()
	result, wire := r.toolResult(15 * time.Second)
	elapsed := time.Since(r.started)
	status := r.status(queried.ForegroundWaiters[0].JobTarget)
	if elapsed < time.Second || !result.IsError || wire["job_state"] != "terminal" || wire["waiter_state"] != "terminal" || wire["notice"] != nil ||
		status.Job.Outcome != seam.JobCancelled || status.Waiter == nil || status.Waiter.FenceReason != seam.JobFenceExecutionDeadline {
		t.Fatalf("the unmoved command did not stop at its limit after %s: %s / %+v %+v", elapsed, result.Content, status.Job, status.Waiter)
	}
	if !strings.Contains(r.logs.String(), "decision=execution_deadline_first") {
		t.Fatal("the limit's receipt does not say the deadline decided")
	}
	r.finish()
}
