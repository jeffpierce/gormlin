package dag

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A task whose attempt failed because the provider was briefly unable (an
// overloaded_error, a rate limit, a 5xx) is not failed. The provider's own
// typed error says "safe after backoff", and the in-turn retry in
// internal/message stops after 60 s and never repeats a turn that already
// streamed output, so the turn ends failed. The task waits instead and is
// started again on the same route and model, exactly as the person's Retry
// does it (retryAttempt): a fresh attempt, a fresh worktree. 2026-11-23 01:41
// PT: Anthropic overloaded every worker of one run, each task went straight to
// failed, and nothing retried for nine hours.
//
// The failed attempt keeps its truthful state. The task shows as pending with
// its cause and next try time in Reason, so the run counts it as an attempt in
// flight: the run stays running and its dependents stay pending. The person's
// Retry, Cancel and Stop act on a waiting task at once and end the wait.
const (
	reasonTransientWait         = "waiting_to_retry"
	reasonCancelledWhileWaiting = "cancelled_while_waiting_to_retry"
	rulerHostRetry              = "host_auto_retry"
)

// The waits before automatic attempts, then every transientEvery, until the
// delays add up to transientBudget; after that the task fails with its last
// cause. Variables so a test can run the schedule on its own clock.
var (
	transientLadder = []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute}
	transientEvery  = 10 * time.Minute
	transientBudget = 2 * time.Hour
	transientClock  = time.Now
)

// transientRetryDoc is a task's retry book: whether it waits now, for which
// failed attempt and until when, and what the waits so far add up to.
type transientRetryDoc struct {
	Waiting    bool          `json:"waiting,omitempty"`
	AttemptID  seam.OpaqueID `json:"attempt_id,omitempty"` // the failed attempt the wait follows
	NextAt     string        `json:"next_at,omitempty"`
	Cause      string        `json:"cause,omitempty"`
	StartError string        `json:"start_error,omitempty"` // why the last automatic start was refused
	Waits      int           `json:"waits"`                 // delays scheduled so far: the step on the ladder
	WaitedMS   int64         `json:"waited_ms"`             // their sum, against transientBudget
	Started    int           `json:"started,omitempty"`     // automatic attempts begun; they do not count against maxAttempts
}

func (t *taskDoc) waitingToRetry() bool {
	return t != nil && t.QueuedRetry == nil && t.Retry != nil && t.Retry.Waiting && t.State == "pending"
}

// autoRetriedAttempts is how many attempts of the task the host started itself.
func autoRetriedAttempts(t *taskDoc) int {
	if t == nil || t.Retry == nil {
		return 0
	}
	return t.Retry.Started
}

func transientDelay(waits int) time.Duration {
	if waits < len(transientLadder) {
		return transientLadder[waits]
	}
	return transientEvery
}

// transientProviderFailure reports whether a failed attempt's typed error is
// the provider being briefly unable, by the provider adapters' own
// classification: safe after backoff and transient, raised by the provider,
// the transport or the stream. A cause-dependent error counts only when its
// cause is a rate limit, an overload or a 5xx. A refused credential, a
// rejected request, a context overflow or a route that changed under the turn
// are not transient and fail the task at once.
func transientProviderFailure(e *seam.TypedError) bool {
	if e == nil || e.Presentation != seam.PresentationTransient {
		return false
	}
	switch e.Phase {
	case seam.PhaseProvider, seam.PhaseTransport, seam.PhaseStream:
	default:
		return false
	}
	switch e.Retryability {
	case seam.RetrySafeAfterBackoff:
		return true
	case seam.RetryCauseDependent:
		if e.Code == seam.CodeRateLimited {
			return true
		}
		switch e.UnderlyingCause.ProviderStatus {
		case "429", "500", "502", "503", "504", "529":
			return true
		}
		switch e.UnderlyingCause.Type {
		case "overloaded", "overloaded_error", "unavailable", "server_error", "deadline_exceeded", "provider_internal_error", "api_error", "rate_limited", "rate_limit_error":
			return true
		}
	}
	return false
}

// waitOnTransientFailure runs where a reconcile would mark the current task
// failed. It reports true when the task now waits instead.
func (s *Store) waitOnTransientFailure(log *slog.Logger, r *runDoc, t *taskDoc, a *attemptDoc, o seam.ChildResultObservation, cause string) bool {
	if o.Outcome != seam.OutcomeFailed || r.StopRequested || a.CancelRequested || !transientProviderFailure(o.Error) {
		return false
	}
	return scheduleTransientWait(log, r, t, a, cause, "")
}

// scheduleTransientWait puts the task of failed attempt a into its next wait.
// It reports false when the waits would pass the budget: the task then fails
// with this cause, which the caller records. One WARN when a task starts
// waiting, INFO for each later wait, WARN when it gives up; nothing per tick.
func scheduleTransientWait(log *slog.Logger, r *runDoc, t *taskDoc, a *attemptDoc, cause, startError string) bool {
	d := t.Retry
	if d == nil {
		d = &transientRetryDoc{}
		t.Retry = d
	}
	delay := transientDelay(d.Waits)
	waited := time.Duration(d.WaitedMS) * time.Millisecond
	if waited+delay > transientBudget {
		d.Waiting, d.NextAt = false, ""
		r.appendLog("transient_retry_gave_up", string(t.ID), string(a.ID), cause, "")
		log.Warn("DAG transient retry gave up", "module", "dag", "run_id", r.RunID, "task_id", t.ID, "attempt_id", a.ID, "attempt", a.Ordinal,
			"cause", cause, "retries", d.Started, "waited", waited.Round(time.Second).String(), "budget", transientBudget.String(),
			"effect", "the task fails with this cause; the person's Retry starts it again")
		return false
	}
	first := d.Waits == 0
	at := transientClock().Add(delay)
	d.Waiting, d.AttemptID, d.Cause, d.StartError = true, a.ID, cause, startError
	d.NextAt, d.Waits, d.WaitedMS = at.UTC().Format(time.RFC3339Nano), d.Waits+1, d.WaitedMS+delay.Milliseconds()
	t.State, t.Reason = "pending", transientWaitReason(d, at)
	r.appendLog("transient_retry_waiting", string(t.ID), string(a.ID), t.Reason, "")
	fields := []any{"module", "dag", "run_id", r.RunID, "task_id", t.ID, "attempt_id", a.ID, "cause", cause, "attempt", a.Ordinal, "next_try_in", delay.String(),
		"effect", "the task waits and is started again on its own route and model; Retry, Cancel and Stop act at once"}
	if first {
		log.Warn("DAG task waiting to retry after a transient provider failure", fields...)
	} else {
		log.Info("DAG task waiting to retry again", fields...)
	}
	return true
}

// transientWaitReason is what the Board shows for a waiting task.
func transientWaitReason(d *transientRetryDoc, at time.Time) string {
	text := reasonTransientWait + ": " + d.Cause + "; retry " + strconv.Itoa(d.Started+1) + " at " + at.Local().Format("15:04:05")
	if d.StartError != "" {
		text += "; the last start was refused: " + d.StartError
	}
	return text
}

// cancelTransientWait settles the person's cancel of a waiting task: the task
// is cancelled now and nothing will start it. The failed attempt keeps its
// outcome.
func cancelTransientWait(r *runDoc, t *taskDoc, a *attemptDoc) {
	t.Retry.Waiting, t.Retry.NextAt = false, ""
	t.State, t.Reason, t.Pending = "cancelled", reasonCancelledWhileWaiting, nil
	r.appendLog("task_cancelled", string(t.ID), string(a.ID), reasonCancelledWhileWaiting, "")
	refreshRunState(r)
	r.touch()
}

// noteTransientRetryStart runs in the write that reserves a new attempt. The
// host's own retry ends the wait and counts; a retry by a person starts a
// fresh budget.
func noteTransientRetryStart(ctx context.Context, r *runDoc, t *taskDoc, attemptID seam.OpaqueID) {
	if t.Retry == nil {
		return
	}
	if !autoRetryFrom(ctx) {
		t.Retry = nil
		return
	}
	t.Retry.Waiting, t.Retry.NextAt, t.Retry.StartError = false, "", ""
	t.Retry.Started++
	r.appendLog("transient_retry_started", string(t.ID), string(attemptID), fmt.Sprintf("automatic retry %d after waiting %s", t.Retry.Started, (time.Duration(t.Retry.WaitedMS)*time.Millisecond).Round(time.Second)), "")
}

type autoRetryKey struct{}

// withAutoRetry marks a retry the host starts for a waiting task: it never
// reopens a stopped run and is recorded as the host's, not the person's.
func withAutoRetry(ctx context.Context) context.Context {
	return context.WithValue(ctx, autoRetryKey{}, true)
}

func autoRetryFrom(ctx context.Context) bool {
	auto, _ := ctx.Value(autoRetryKey{}).(bool)
	return auto
}
