package workexecution

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
)

// attemptRestart classifies one restarted child against fresh evidence and
// delivers what the classification found. It reports whether the entry is
// settled. Delivery is given the same budget as the classification, sized to
// the retained history it reads, and reads that history at one pinned instant.
func (e *Executor) attemptRestart(ctx context.Context, entry *restartEntry, revision uint64, remaining int) bool {
	entry.attempts++
	start, seen := time.Now(), e.store.RetainedHistoryVersion()
	c, err := e.store.ClassifyRestartCandidate(ctx, entry.candidate)
	err = at("classify_restart_child", err)
	if review := (conversation.RestartReviewError{}); errors.As(err, &review) {
		e.restartLeftForReview(entry, c, err, time.Since(start), remaining)
		return true
	}
	done := err == nil && (c.Case == conversation.RestartDelivered || c.Case == conversation.RestartNoDelivery)
	deliverCtx, cancel := context.WithTimeout(ctx, conversation.RestartInspectionBudget(c.Inspection.TranscriptBytes, c.Inspection.Transcripts))
	defer cancel()
	deliverCtx = e.store.PinRetainedHistory(deliverCtx)
	if err == nil && !done && c.Delivery == nil {
		e.log.Warn("restart result lacks parent selection", "receipt", true, "work_origin_id", safeID(entry.candidate.Origin), "effect", "no payer selected; child remains interrupted for operator review")
		if c.Case == conversation.RestartDecision || c.Case == conversation.RestartResult {
			err = e.captureRestartOutcomeForReview(deliverCtx, c)
		} else {
			done = true
		}
	}
	if err == nil && !done && c.Delivery != nil {
		err = e.deliverRestarted(deliverCtx, c, revision)
		done = err == nil && !c.ContinueOrigin
	}
	if err != nil {
		entry.retry, entry.seen = nextRestartRetry(entry.retry), seen
		entry.held++
		e.restartHeld(entry, c, err, time.Since(start))
		return false
	}
	entry.seen = ""
	if done {
		e.restartSettled(entry, c, time.Since(start), remaining)
	}
	return done
}

// restartSettled ends the entry's hold episodes without a line each and logs
// the one settlement line, with the same fields a held attempt carries.
func (e *Executor) restartSettled(entry *restartEntry, c conversation.ChildRestartCase, elapsed time.Duration, remaining int) {
	for key := range entry.warned {
		e.notes.Clear(key)
	}
	e.log.Info("restart result reconciled", "receipt", true, "work_origin_id", safeID(entry.candidate.Origin), "result_id", safeID(c.ResultID),
		"disposition", c.Case, "attempt", entry.attempts, "held_attempts", entry.held, "elapsed", elapsed.Round(time.Millisecond),
		"deadline", c.Inspection.Deadline, "transcript_bytes", c.Inspection.TranscriptBytes, "transcripts", c.Inspection.Transcripts, "remaining", remaining)
}

// restartLeftForReview settles an entry whose history only a person can
// reconcile. Its job stays interrupted, which is how the child is shown, and
// it is not read again on a timer; this line is its receipt.
func (e *Executor) restartLeftForReview(entry *restartEntry, c conversation.ChildRestartCase, err error, elapsed time.Duration, remaining int) {
	for key := range entry.warned {
		e.notes.Clear(key)
	}
	e.log.Warn("restarted child left for operator review", "receipt", true, "work_origin_id", safeID(entry.candidate.Origin), "result_id", safeID(c.ResultID),
		"attempt", entry.attempts, "elapsed", elapsed.Round(time.Millisecond), "deadline", c.Inspection.Deadline,
		"transcript_bytes", c.Inspection.TranscriptBytes, "transcripts", c.Inspection.Transcripts, "remaining", remaining,
		"cause", boundedError(err), "detail", causeDetail(err), "effect", "child remains interrupted; nothing is delivered or retried until the next start")
}

// restartHeld logs one held attempt with what it waited on. Each distinct
// cause of one entry logs at WARN once; a repeat of it logs at DEBUG. The
// entry is read again only after its backoff and a change to retained history.
func (e *Executor) restartHeld(entry *restartEntry, c conversation.ChildRestartCase, err error, elapsed time.Duration) {
	class := causeClass(err)
	key := "restart:" + string(entry.candidate.Origin) + ":" + string(entry.candidate.ResultID) + ":" + class
	if entry.warned == nil {
		entry.warned = map[string]struct{}{}
	}
	entry.warned[key] = struct{}{}
	e.notes.Fail(e.log, slog.LevelWarn, key, class, "restarted child delivery held", "work_origin_id", safeID(entry.candidate.Origin), "result_id", safeID(c.ResultID),
		"attempt", entry.attempts, "elapsed", elapsed.Round(time.Millisecond), "deadline", c.Inspection.Deadline,
		"transcript_bytes", c.Inspection.TranscriptBytes, "transcripts", c.Inspection.Transcripts, "retry_in", entry.retry.delay,
		"cause", boundedError(err), "detail", causeDetail(err), "effect", "retried after backoff once retained history changes; uncertain activation is never replayed")
}
