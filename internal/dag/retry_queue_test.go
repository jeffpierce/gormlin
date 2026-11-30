package dag

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func queuedRetryFixture(t *testing.T) (*Store, seam.DAGTaskCommand) {
	t.Helper()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{homes: h, log: slog.Default()}
	endpoint := setupReplayControlFixture(t, s)
	source := stopSettleAttempt("source", "failed", "failed")
	source.Admission = &seam.ChildAdmission{SchemaVersion: seam.ChildAdmissionSchema, WorkOriginID: source.WorkOriginID,
		Child: seam.ConversationCoordinate{ConversationID: "child", StandingAgentID: "agent", HeadID: "head"}}
	run := &runDoc{RunID: "run", Sequence: 1, Revision: 1, Principal: string(endpoint.PrincipalID),
		State: "failed", CreatedAt: now(), Tasks: []*taskDoc{stopSettleTask("task", "failed", source)}}
	if err := s.persist(run); err != nil {
		t.Fatal(err)
	}
	return s, seam.DAGTaskCommand{Endpoint: endpoint, RunID: run.RunID, TaskID: "task", Action: seam.DAGActionRetry,
		CommandID: "retry", ExpectedAttemptID: "stale-hint"}
}

func TestQueuedRetryReceiptSurvivesStop(t *testing.T) {
	ctx := context.Background()
	s, cmd := queuedRetryFixture(t)
	first, err := s.QueuePlainRetry(ctx, cmd)
	if err != nil || first.Disposition != reasonRetryQueued || first.AttemptID == "" || first.AttemptID == "source" || first.Revision != 2 {
		t.Fatalf("queue receipt: %+v %v", first, err)
	}
	r, job, err := s.exactRun(cmd.RunID)
	if err != nil {
		t.Fatal(err)
	}
	task := r.task(cmd.TaskID)
	if job.State != jobfiles.StateRunning || r.State != "running" || r.StopRequested || task.Current != "source" ||
		task.State != "failed" || len(task.Attempts) != 1 || task.Attempts[0].Results[0].Outcome != "failed" ||
		task.QueuedRetry.AttemptID != first.AttemptID || task.QueuedRetry.ChildCommandID == "" || task.QueuedRetry.By.Actor != rulerOperator {
		t.Fatalf("unexpected durable queue: %+v %+v, envelope=%s", task, task.QueuedRetry, job.State)
	}
	keys, err := s.PendingRetryKeys(cmd.RunID)
	if err != nil || len(keys) != 1 || keys[0] != (QueuedRetryKey{RunID: cmd.RunID, TaskID: cmd.TaskID, CommandID: cmd.CommandID}) || s.reg.loaded {
		t.Fatalf("exact keys: %+v %v registry loaded=%v", keys, err, s.reg.loaded)
	}
	view, err := s.QueryDAG(ctx, seam.DAGQuery{Endpoint: cmd.Endpoint, RunID: cmd.RunID})
	if err != nil || view.Run == nil || view.Run.Progress.Active != 1 || view.Run.Progress.Failed != 0 ||
		view.Run.Tasks[0].State != "pending" || view.Run.Tasks[0].Reason != reasonRetryQueued {
		t.Fatalf("queued projection: %+v %v", view.Run, err)
	}
	if err := s.homes.Jobs.Archive(string(cmd.RunID)); err == nil {
		t.Fatal("archived a run with a queued retry")
	}
	changed := cmd
	changed.ExpectedAttemptID = "other-hint"
	_, err = s.QueuePlainRetry(ctx, changed)
	requireQueueCause(t, err, "command_reused")
	changed.CommandID = "other-command"
	_, err = s.QueuePlainRetry(ctx, changed)
	requireQueueCause(t, err, "retry_already_queued")

	stop := cmd
	stop.Action, stop.CommandID = seam.DAGActionStopRun, "stop"
	out, err := s.ControlDAG(ctx, stop)
	if err != nil || out.Disposition != "stop_requested" {
		t.Fatalf("stop queued terminal source: %+v %v", out, err)
	}
	keys, err = s.PendingRetryKeys(cmd.RunID)
	if err != nil || len(keys) != 0 {
		t.Fatalf("stop left queued work: %+v %v", keys, err)
	}
	again, err := s.QueuePlainRetry(ctx, cmd)
	if err != nil || again != first {
		t.Fatalf("replayed receipt: first=%+v again=%+v %v", first, again, err)
	}

	cmd.CommandID = "reopen"
	out, err = s.QueuePlainRetry(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	r, _, err = s.exactRun(cmd.RunID)
	if err != nil {
		t.Fatal(err)
	}
	seq := r.task(cmd.TaskID).QueuedRetry.StopSequence
	if !r.StopRequested || seq == 0 || seq != r.StopSequence {
		t.Fatalf("queue cleared or failed to pin the saved stop: %+v", r)
	}
	cold := &Store{homes: s.homes, conversations: s.conversations, configuration: s.configuration, log: s.log}
	view, err = cold.QueryDAG(ctx, seam.DAGQuery{Endpoint: cmd.Endpoint, RunID: cmd.RunID})
	if err != nil || view.Run == nil || !view.Run.StopRequested || view.Run.State != "running" ||
		view.Run.Tasks[0].Reason != reasonRetryQueued || view.Run.Revision != out.Revision {
		t.Fatalf("cold load did not preserve the stopped run's accepted queue: %+v %v", view.Run, err)
	}
	stop.CommandID = "stop-again"
	if _, err = s.ControlDAG(ctx, stop); err != nil {
		t.Fatal(err)
	}
	r, _, err = s.exactRun(cmd.RunID)
	if err != nil || r.task(cmd.TaskID).QueuedRetry != nil || r.StopSequence <= seq || r.State != "failed" {
		t.Fatalf("superseding stop failed: %+v %v", r, err)
	}
}

func TestQueuedRetryCancelPinsAcrossDelivery(t *testing.T) {
	ctx := context.Background()
	s, cmd := queuedRetryFixture(t)
	cancel := cmd
	cancel.Action, cancel.CommandID = seam.DAGActionCancel, "cancel-old"
	before, _, err := s.PrepareStop(ctx, cancel)
	if err != nil {
		t.Fatal(err)
	}
	queued, err := s.QueuePlainRetry(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := s.RecordStop(ctx, before); err != nil || out.Disposition != "already_terminal" {
		t.Fatalf("cancel passed before queue: %+v %v", out, err)
	}
	cancel.CommandID = "cancel-queued"
	decision, targets, err := s.PrepareStop(ctx, cancel)
	if err != nil || len(targets) != 0 || decision.attempt != queued.AttemptID || decision.queuedCommand != cmd.CommandID {
		t.Fatalf("cancel pin: %+v %+v %v", decision, targets, err)
	}

	if out, err := s.RecordStop(ctx, decision); err != nil || out.Disposition != "cancelled" || out.AttemptID != queued.AttemptID {
		t.Fatalf("cancel saved queue: %+v %v", out, err)
	}
	cmd.CommandID = "replacement-retry"
	queued, err = s.QueuePlainRetry(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := s.RecordStop(ctx, decision); err != nil || out.Disposition != "already_terminal" {
		t.Fatalf("old queued cancel reached its replacement: %+v %v", out, err)
	}
	decision, _, err = s.PrepareStop(ctx, cancel)
	if err != nil {
		t.Fatal(err)
	}

	// Model the next leaf's atomic promotion between delivery and recording.
	err = s.mutateRun(cmd.RunID, true, func(r *runDoc) error {
		task := r.task(cmd.TaskID)
		task.Attempts = append(task.Attempts, &attemptDoc{ID: task.QueuedRetry.AttemptID, State: "pending"})
		task.QueuedRetry, task.Current, task.State = nil, queued.AttemptID, "pending"
		r.touch()
		return nil
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := s.RecordStop(ctx, decision); err != nil || out.AttemptID != queued.AttemptID || out.Disposition != "cancel_requested" {
		t.Fatalf("cancel promoted retry: %+v %v", out, err)
	}
	r, _, err := s.exactRun(cmd.RunID)
	if err != nil || !r.currentAttempt(r.task(cmd.TaskID)).CancelRequested {
		t.Fatalf("promoted reservation was never fenced: %+v %v", r, err)
	}
}

func TestQueuedRetryIntentNeedsMatchingCommittedMarker(t *testing.T) {
	ctx := context.Background()
	s, cmd := queuedRetryFixture(t)
	request, err := canonicalDAGControlRequest(cmd)
	if err != nil {
		t.Fatal(err)
	}
	req := jobfiles.DAGReplayRequest{PrincipalID: string(cmd.Endpoint.PrincipalID), CommandID: string(cmd.CommandID),
		Operation: string(cmd.Action), RunID: string(cmd.RunID), CanonicalRequest: request}
	begin, err := s.findOrBeginReplay(ctx, req)
	if err != nil || !begin.Created {
		t.Fatalf("seed intent: %+v %v", begin, err)
	}
	_, err = s.QueuePlainRetry(ctx, cmd)
	requireQueueCause(t, err, "command_already_started")
	first, err := s.acceptQueuedRetry(ctx, cmd, begin, request)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.mutateRun(cmd.RunID, true, func(r *runDoc) error {
		r.ControlReplay[begin.Job.ID].IntentGeneration++
		r.touch()
		return nil
	}, nil); err != nil {
		t.Fatal(err)
	}
	_, err = s.QueuePlainRetry(ctx, cmd)
	requireQueueCause(t, err, "command_already_started")
	if err := s.mutateRun(cmd.RunID, true, func(r *runDoc) error {
		r.ControlReplay[begin.Job.ID].IntentGeneration = begin.Record.Generation
		r.touch()
		return nil
	}, nil); err != nil {
		t.Fatal(err)
	}
	if replay, err := s.QueuePlainRetry(ctx, cmd); err != nil || replay != first {
		t.Fatalf("confirmed intent did not replay original committed receipt: %+v %v", replay, err)
	}
}

func TestQueuedRetryRefusesRunningChildAndCorruptHistory(t *testing.T) {
	ctx := context.Background()
	s, cmd := queuedRetryFixture(t)
	job := jobfiles.Job{ID: "origin-source", Kind: jobfiles.TrackedChildKind, State: jobfiles.StateRunning, Body: []byte(`{}`)}
	if err := s.homes.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}
	_, err := s.QueuePlainRetry(ctx, cmd)
	requireQueueCause(t, err, "retry_attempt_live")
	job.State = jobfiles.StateFailed
	if err := s.homes.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}

	cmd.CommandID = "corrupt-intent"
	request, err := canonicalDAGControlRequest(cmd)
	if err != nil {
		t.Fatal(err)
	}
	req := jobfiles.DAGReplayRequest{PrincipalID: string(cmd.Endpoint.PrincipalID), CommandID: string(cmd.CommandID),
		Operation: string(cmd.Action), RunID: string(cmd.RunID), CanonicalRequest: request}
	begin, err := s.findOrBeginReplay(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	broken := begin.Job
	broken.Body = []byte(`{}`)
	if err := s.homes.Files.WriteJSON(jobfiles.KindFolder(broken.Kind)+"/"+broken.ID+".json", broken); err != nil {
		t.Fatal(err)
	}
	_, err = s.QueuePlainRetry(ctx, cmd)
	requireQueueCause(t, err, "replay_history_unreadable")
	if keys, err := s.PendingRetryKeys(cmd.RunID); err != nil || len(keys) != 0 {
		t.Fatalf("refusal queued work: %+v %v", keys, err)
	}
}

func requireQueueCause(t *testing.T, err error, cause string) {
	t.Helper()
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != cause {
		t.Fatalf("wanted %s, got %v", cause, err)
	}
}
