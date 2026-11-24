package dag

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	reasonRetryGitUnconfirmed   = "retry_worktree_unconfirmed"
	reasonRetryChildUnconfirmed = "retry_child_unconfirmed"
	reasonRetrySourceStopping   = "retry_source_stopping"
)

type queuedExecutionKey struct{}

type queuedExecution struct {
	key          QueuedRetryKey
	queued       queuedRetryDoc
	source       *attemptDoc
	grant        retryGrant
	gitCleaned   bool
	knownNoChild bool
	stopSequence int64
	started      time.Time
}

func queuedExecutionFrom(ctx context.Context) *queuedExecution {
	execution, _ := ctx.Value(queuedExecutionKey{}).(*queuedExecution)
	return execution
}

// ExecuteQueuedRetry consumes one durable public acceptance on the host's
// lifetime. Repeating the key after reservation or a control fence is a no-op.
func (s *Store) ExecuteQueuedRetry(ctx context.Context, key QueuedRetryKey) (err error) {
	if key.RunID == "" || key.TaskID == "" || key.CommandID == "" {
		return invalid("retry_queue_key", "The exact queued Retry identity is required.")
	}
	lifetime := ctx
	ctx, flushNotifications := conversation.StateNotificationScope(ctx)
	defer flushNotifications()
	started := time.Now()
	execution := &queuedExecution{key: key, started: started}
	defer func() {
		if err != nil {
			s.log.Info("DAG queued retry execution returned", "module", "dag", "run_id", key.RunID, "task_id", key.TaskID,
				"command_id", key.CommandID, "attempt_id", execution.queued.AttemptID, "cause", queuedRetryCause(err),
				"elapsed_ms", time.Since(started).Milliseconds())
		}
	}()
	release, err := s.tryRunAdmission(ctx, key.RunID, false)
	if err != nil {
		return err
	}
	ctx, notices := beginAdmissionNotices(ctx)
	defer releaseAdmission(release, notices)

	run, _, err := s.exactRun(key.RunID)
	if err != nil {
		return err
	}
	task := run.task(key.TaskID)
	if task == nil || task.QueuedRetry == nil || task.QueuedRetry.CommandID != key.CommandID || task.QueuedRetry.Blocked != "" {
		return nil
	}
	execution.queued = *task.QueuedRetry
	execution.stopSequence, _ = lastStop(run)
	execution.log(ctx, s, "claimed", "")
	if s.queuedEnrollmentFenced(execution) {
		return admissionBusy("Stop or Cancel is being recorded for the queued Retry.")
	}
	// The reader and callbacks use only this run. The retained queue is the
	// authority; a live/reopened foreground turn is never queried as caller.
	ctx = context.WithValue(ctx, queuedExecutionKey{}, execution)
	if err = s.executeQueuedRetry(ctx, lifetime, run, execution); err != nil && ctx.Err() == nil && !taskAdmissionBusy(err) && queuedRetryCause(err) != reasonRetrySourceStopping {
		if settleErr := s.settleQueuedRetry(ctx, execution, err); settleErr != nil {
			return errors.Join(err, settleErr)
		}
	}
	return err
}

func (s *Store) executeQueuedRetry(ctx, lifetime context.Context, run *runDoc, e *queuedExecution) error {
	if e.queued.GitStarted {
		return held(reasonRetryGitUnconfirmed, "The previous execution may have prepared a worktree. Inspect its exact attempt before retrying.")
	}
	source, err := s.checkQueuedExecutionSource(e, run)
	if err != nil {
		return err
	}
	e.source = source
	e.grant = retryGrant{by: e.queued.By, allowed: true}
	if run.StopRequested && e.queued.ReviewerRerun {
		e.grant.reopen = &runReopen{by: e.queued.By, stopSequence: e.stopSequence}
	} else if run.StopRequested {
		e.grant.reopen, err = newRunReopen(run, e.key.TaskID, e.queued.By)
		if err != nil {
			return err
		}
	}
	cmd := seam.DAGTaskCommand{Action: seam.DAGActionRetry, RunID: e.key.RunID, TaskID: e.key.TaskID, CommandID: e.key.CommandID,
		ExpectedAttemptID: source.ID}
	if !e.queued.ReviewerRerun {
		if err = s.qualifyPlainRetry(ctx, run, cmd, source.WorkOriginID, &e.grant); err != nil {
			return err
		}
	}
	abandoned, err := s.localRetrySource(ctx, source.WorkOriginID)
	if err != nil {
		return err
	}
	if abandoned.ReceiptID != "" {
		e.grant.direct = directInterrupted
	}
	if err = s.checkQueuedRetryChild(source.WorkOriginID); err != nil {
		return err
	}
	producer, _, err := s.OpenWorkProducer(ctx, lifetime, e.key.RunID)
	if err != nil {
		return err
	}
	_, err = s.admitTaskLocked(withRunReopen(ctx, e.grant.reopen), producer, e.key.RunID, e.key.TaskID, true)
	if err == nil {
		s.logRunReopened(ctx, e.grant.reopen, e.key.RunID, e.key.TaskID)
	}
	return err
}

func (s *Store) checkQueuedExecutionSource(e *queuedExecution, run *runDoc) (*attemptDoc, error) {
	t := run.task(e.key.TaskID)
	if t == nil || t.QueuedRetry == nil || *t.QueuedRetry != e.queued {
		return nil, held("retry_queue_changed", "The accepted Retry was cancelled or replaced.")
	}
	stop, _ := lastStop(run)
	if stop != e.stopSequence || (run.StopRequested && stop != e.queued.StopSequence) {
		return nil, held("run_stop_requested", "A later Stop fenced this Retry.")
	}
	if !validActionID(string(e.queued.AttemptID)) || !validActionID(string(e.queued.ChildCommandID)) ||
		(e.queued.By.Actor != rulerOperator && e.queued.By.Actor != rulerParentAgent) {
		return nil, invalid("retry_queue_identity", "The accepted Retry lacks its exact attempt, child command or ruler.")
	}
	if _, attempt := run.attempt(e.queued.AttemptID); attempt != nil {
		return nil, conflict("retry_attempt_exists", "The accepted Retry's attempt identity is already in use.")
	}
	a := run.currentAttempt(t)
	if a == nil || a.ID != e.queued.SourceAttemptID || (e.source != nil &&
		(a.State != e.source.State || a.WorkOriginID != e.source.WorkOriginID || a.CancelRequested != e.source.CancelRequested)) {
		return nil, held("retry_source_changed", "The accepted Retry's source attempt changed.")
	}
	if e.queued.WaitForSource && !terminalAttempt(a.State) {
		return nil, held(reasonRetrySourceStopping, "Retry is waiting for the previous child to stop.")
	}
	if e.queued.ReviewerRerun {
		return reviewRerunSource(run, t)
	}
	return s.qualifiedQueuedRetrySource(run, t, false)
}

func (e *queuedExecution) log(ctx context.Context, s *Store, stage, cause string) {
	s.admissionLogger(ctx).Info("DAG queued retry stage", "module", "dag", "run_id", e.key.RunID, "task_id", e.key.TaskID,
		"command_id", e.key.CommandID, "attempt_id", e.queued.AttemptID, "source_attempt_id", e.queued.SourceAttemptID,
		"child_command_id", e.queued.ChildCommandID, "stop_sequence", e.queued.StopSequence, "stage", stage, "cause", cause,
		"worktree_path", e.queued.WorktreePath, "worktree_branch", e.queued.WorktreeBranch, "worktree_start", e.queued.WorktreeStart,
		"queue_age_ms", e.started.Sub(parseTime(e.queued.QueuedAt)).Milliseconds(), "elapsed_ms", time.Since(e.started).Milliseconds())
}

func queuedRetryCause(err error) string {
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.UnderlyingCause.Type != "" {
		return typed.UnderlyingCause.Type
	}
	return diagnosticCause(err)
}
