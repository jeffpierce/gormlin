package dag

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func expiredAdmissionProducer(t *testing.T, f *retryFixture) *conversation.WorkProducer {
	t.Helper()
	lifetime, cancel := context.WithCancel(f.ctx)
	producer, _, err := f.s.OpenWorkProducer(f.ctx, lifetime, f.run)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	return producer
}

func cleanupUnresolvedAdmissionForTest(t *testing.T, f *retryFixture, taskID seam.OpaqueID) {
	t.Helper()
	root, err := f.h.Jobs.TryAuthorityID(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	key := preparedAdmissionKey{root: string(root), run: string(f.run), task: string(taskID)}
	t.Cleanup(func() {
		preparedAdmissions.Lock()
		action := preparedAdmissions.items[key]
		if action != nil {
			delete(preparedAdmissions.items, key)
			preparedAdmissions.gitBytes -= action.gitBytes
		}
		preparedAdmissions.Unlock()
		if action != nil {
			action.use.finish()
		}
	})
}

func TestRetryAtCarriesRulingToBuilderAndReviewerAndReplaysOnce(t *testing.T) {
	ctx := context.Background()
	s, run, endpoint, _ := heldReviewRun(t)
	workID := run.Tasks[0].ID
	cmd := seam.DAGTaskCommand{Endpoint: endpoint, CommandID: "ruling-once", RunID: run.RunID, TaskID: workID, ExpectedAttemptID: "work-attempt",
		Action: seam.DAGActionRetryAt, RetryChoice: "member:0", Reason: "keep the parser change; add a regression note"}
	first, err := s.ControlDAG(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.ControlDAG(ctx, cmd)
	if err != nil || second.ReceiptID != first.ReceiptID {
		t.Fatalf("control replay = %+v, %v; first=%+v", second, err, first)
	}
	if err := s.read(run.RunID, func(saved *runDoc) error {
		builder, reviewer := saved.task(workID), saved.task("reviewer")
		if builder.Pending == nil || builder.Pending.Ruling != cmd.Reason || builder.Pending.Reasons != "needs better evidence" {
			t.Fatalf("builder pending escalation: %+v", builder.Pending)
		}
		if reviewer.ReviewContext == nil || reviewer.ReviewContext.Decision != "reject" || reviewer.ReviewContext.Reasons != "needs better evidence" || reviewer.ReviewContext.Ruling != cmd.Reason {
			t.Fatalf("review context: %+v", reviewer.ReviewContext)
		}
		wantRuling := fmt.Sprintf("Orchestrator ruling on this review (ruled by operator at %s):\n%s", builder.Pending.RuledAt, cmd.Reason)
		if got := rulingInput(builder.Pending); got != wantRuling {
			t.Fatalf("ruling block=%q want=%q", got, wantRuling)
		}
		if got, want := rejectionNote(builder.Pending), "A reviewer rejected the previous attempt of this task. Their reasons:\nneeds better evidence\nAddress them in this attempt."; got != want {
			t.Fatalf("reviewer reasons=%q want=%q", got, want)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestReviewRulingAndTaskNoteReachAdmittedChildInput(t *testing.T) {
	f := newRetryFixture(t)
	const ruling = "keep the parser change and cover the empty input"
	const note = "check the empty input case before reporting completion"
	ruledAt, notedAt := now(), now()
	if err := f.s.admissionMutate(f.ctx, f.run, func(r *runDoc) error {
		t := r.task("task")
		t.Current, t.State = "previous", "pending"
		t.Attempts = []*attemptDoc{{ID: "previous", Ordinal: 1, State: "completed"}}
		t.Pending = &pendingEscalation{Reasons: "the empty input case is missing", Ruling: ruling, RuledAt: ruledAt, Actor: rulerOperator}
		t.PendingNote = &taskNoteDoc{Text: note, Actor: rulerOperator, CreatedAt: notedAt}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	admitted, err := f.s.admitTask(f.ctx, f.producer(), f.run, "task", true)
	if err != nil {
		t.Fatalf("real task admission: %v", err)
	}
	if admitted.Child.ConversationID == "" {
		t.Fatal("admission returned no child coordinate")
	}
	var joined string
	if err := f.s.read(f.run, func(r *runDoc) error {
		for _, context := range r.task("task").Attempts[1].InputContext {
			joined += context.Text + "\n"
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	wants := []string{
		"A reviewer rejected the previous attempt of this task. Their reasons:\nthe empty input case is missing",
		fmt.Sprintf("Orchestrator ruling on this review (ruled by operator at %s):\n%s", ruledAt, ruling),
		fmt.Sprintf("Orchestrator note (added by operator at %s):\n%s", notedAt, note),
	}
	for _, want := range wants {
		if !strings.Contains(joined, want) {
			t.Fatalf("admitted child input omitted %q: %q", want, joined)
		}
	}
	if err := f.s.read(f.run, func(r *runDoc) error {
		a := r.task("task").Attempts[1]
		if len(a.InputContext) != 3 {
			t.Fatalf("attempt input context=%+v", a.InputContext)
		}
		for _, context := range a.InputContext {
			if context.Bytes != len(context.Text) {
				t.Fatalf("context byte receipt=%+v", context)
			}
		}
		if r.task("task").PendingNote != nil || r.task("task").Pending != nil {
			t.Fatal("delivered context remained pending")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRetryRetainsExactChildCommandBlocksForRecovery(t *testing.T) {
	f := newRetryFixture(t)
	cleanupUnresolvedAdmissionForTest(t, f, "task")
	const ruling = "keep the parser change and cover the empty input"
	const note = "check the empty input case before reporting completion"
	ruledAt, notedAt := now(), now()
	if err := f.s.admissionMutate(f.ctx, f.run, func(r *runDoc) error {
		t := r.task("task")
		t.Current, t.State = "previous", "pending"
		t.Attempts = []*attemptDoc{{ID: "previous", Ordinal: 1, State: "completed"}}
		t.Pending = &pendingEscalation{Reasons: "the empty input case is missing", Ruling: ruling, RuledAt: ruledAt, Actor: rulerOperator}
		t.PendingNote = &taskNoteDoc{Text: note, Actor: rulerOperator, CreatedAt: notedAt}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.admitTask(f.ctx, expiredAdmissionProducer(t, f), f.run, "task", true); err == nil {
		t.Fatal("expired child producer unexpectedly admitted")
	} else {
		var typed seam.TypedError
		if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "producer_capability_ended" {
			t.Fatalf("admission failure=%v", err)
		}
	}
	if err := f.s.read(f.run, func(r *runDoc) error {
		task := r.task("task")
		cmd := task.Attempts[1].AdmissionPending
		if cmd == nil {
			t.Fatal("reserved attempt did not retain ChildCreateCommand")
		}
		want := []string{
			"do task",
			"A reviewer rejected the previous attempt of this task. Their reasons:\nthe empty input case is missing\nAddress them in this attempt.",
			fmt.Sprintf("Orchestrator ruling on this review (ruled by operator at %s):\n%s", ruledAt, ruling),
			fmt.Sprintf("Orchestrator note (added by operator at %s):\n%s", notedAt, note),
		}
		if len(cmd.Input.Blocks) != len(want) {
			t.Fatalf("ChildCreateCommand blocks=%+v", cmd.Input.Blocks)
		}
		for i, block := range cmd.Input.Blocks {
			if block.Type != seam.ContentBlockText || block.Text != want[i] {
				t.Fatalf("ChildCreateCommand block[%d]=%+v want=%q", i, block, want[i])
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestReReviewAdmissionReceivesPriorVerdictAndRuling(t *testing.T) {
	f := newRetryFixture(t)
	cleanupUnresolvedAdmissionForTest(t, f, "task")
	const ruling = "recheck the boundary condition"
	ruledAt := now()
	if err := f.s.admissionMutate(f.ctx, f.run, func(r *runDoc) error {
		t := r.task("task")
		t.Current, t.State = "prior-review", "pending"
		t.Attempts = []*attemptDoc{{ID: "prior-review", Ordinal: 1, State: "completed"}}
		t.ReviewContext = &reviewContextDoc{Decision: "reject", Reasons: "missing boundary check", Ruling: ruling, Actor: "operator", RuledAt: ruledAt}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.admitTask(f.ctx, expiredAdmissionProducer(t, f), f.run, "task", true); err == nil {
		t.Fatal("expired child producer unexpectedly admitted")
	} else {
		var typed seam.TypedError
		if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "producer_capability_ended" {
			t.Fatalf("re-review admission failure=%v", err)
		}
	}
	if err := f.s.read(f.run, func(r *runDoc) error {
		task := r.task("task")
		if len(task.Attempts) != 2 || len(task.Attempts[1].InputContext) != 1 || task.Attempts[1].AdmissionPending == nil {
			t.Fatalf("re-review input context: %+v", task.Attempts)
		}
		block := task.Attempts[1].InputContext[0]
		want := fmt.Sprintf("Prior verdict for this re-review: reject\nReviewer reasons:\nmissing boundary check\n\nOrchestrator ruling on the previous review (ruled by operator at %s):\n%s", ruledAt, ruling)
		if block.Text != want || block.Bytes != len(want) {
			t.Fatalf("re-review block=%+v want=%q", block, want)
		}
		if got := task.Attempts[1].AdmissionPending.Input.Blocks[1].Text; got != want {
			t.Fatalf("re-review ChildCreateCommand block=%q want=%q", got, want)
		}
		if task.ReviewContext != nil {
			t.Fatal("prior review context remained pending after reservation")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestTaskNoteReplayAndRunningRefusal(t *testing.T) {
	f := newRetryFixture(t)
	cmd := seam.DAGTaskCommand{Endpoint: f.endpoint, CommandID: "note-once", RunID: f.run, TaskID: "task", Action: seam.DAGActionTaskNote, Reason: "include the parser edge case"}
	first, err := f.s.ControlDAG(f.ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.s.read(f.run, func(r *runDoc) error {
		if len(r.ControlReplay) == 0 {
			t.Fatalf("task_note replay marker missing: %+v", r.ControlReplay)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	second, err := f.s.ControlDAG(f.ctx, cmd)
	if err != nil || second.ReceiptID != first.ReceiptID {
		t.Fatalf("task_note replay = %+v, %v", second, err)
	}
	if err = f.s.read(f.run, func(r *runDoc) error {
		if r.task("task").PendingNote == nil || r.task("task").PendingNote.Text != cmd.Reason {
			t.Fatalf("pending note: %+v", r.task("task").PendingNote)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.admitTask(f.ctx, f.producer(), f.run, "task", false); err != nil {
		t.Fatalf("admit noted task: %v", err)
	}
	if err = f.s.read(f.run, func(r *runDoc) error {
		context := r.task("task").Attempts[0].InputContext
		if len(context) != 1 || context[0].Kind != "orchestrator_note" || !strings.Contains(context[0].Text, cmd.Reason) {
			t.Fatalf("admitted note context: %+v", context)
		}
		if r.task("task").PendingNote != nil {
			t.Fatal("admitted note remained pending")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	g := newRetryFixture(t)
	if err = g.s.admissionMutate(g.ctx, g.run, func(r *runDoc) error {
		t := r.task("task")
		t.State = "running"
		t.Current = "running-attempt"
		t.Attempts = append(t.Attempts, &attemptDoc{ID: "running-attempt", State: "running", OperationID: "operation-77"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	cmd = seam.DAGTaskCommand{Endpoint: g.endpoint, CommandID: "note-running", RunID: g.run, TaskID: "task", Action: seam.DAGActionTaskNote, Reason: "another note"}
	_, err = g.s.ControlDAG(g.ctx, cmd)
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "task_note_running" || !strings.Contains(err.Error(), "jobs worker_steer") || !strings.Contains(err.Error(), "operation-77") {
		t.Fatalf("running task refusal = %v", err)
	}
	if logged := g.logs.String(); !strings.Contains(logged, "DAG task note refused") || !strings.Contains(logged, "cause=task_note_running") || !strings.Contains(logged, "worker_operation_id=operation-77") {
		t.Fatalf("running task refusal receipt = %s", logged)
	}
}
