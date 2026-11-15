package workexecution

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
)

const maxRestartDeliveries = 25

type restartEntry struct {
	candidate conversation.ChildRestartCandidate
	retry     retryState
}

// All fields are owned by reconcileMu. Entries are process-local references to
// existing jobs, not enrollments: this queue cannot resume a child's execution.
type restartBacklog struct {
	loaded    bool
	entries   []restartEntry
	cursor    int
	initRetry retryState
}

func nextRestartRetry(old retryState) retryState {
	delay := old.delay * 2
	if delay <= 0 {
		delay = 2 * time.Second
	}
	if delay > maxBackoff {
		delay = maxBackoff
	}
	return retryState{delay: delay, until: time.Now().Add(delay)}
}

func (e *Executor) deliverRestartedChildren(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 700*time.Millisecond)
	defer cancel()
	b := &e.restart
	if err := ctx.Err(); err != nil || time.Now().Before(b.initRetry.until) {
		return
	}
	if !b.loaded {
		candidates, err := e.store.RestartChildCandidates()
		if err != nil {
			b.initRetry = nextRestartRetry(b.initRetry)
			e.notes.Fail(e.log, slog.LevelError, "restart_scan", boundedError(err), "restarted child scan held", "cause", boundedError(err), "effect", "boot-only scan retried with bounded backoff")
			return
		}
		for _, c := range candidates {
			b.entries = append(b.entries, restartEntry{candidate: c})
		}
		b.loaded = true
		e.notes.Recover(e.log, "restart_scan", "restarted child scan recovered")
		e.log.Info("restart result backlog captured", "receipt", true, "candidates", len(b.entries), "max_candidates_per_tick", maxRestartDeliveries)
	}
	if len(b.entries) == 0 {
		return
	}
	snapshot, err := e.readConfig(ctx)
	if err != nil {
		b.initRetry = nextRestartRetry(b.initRetry)
		e.notes.Fail(e.log, slog.LevelWarn, "restart_config", boundedError(err), "restart result configuration held", "cause", boundedError(err), "effect", "backlog retained; retried with bounded backoff")
		return
	}
	b.initRetry = retryState{}
	e.notes.Recover(e.log, "restart_config", "restart result configuration recovered")
	budget := min(maxRestartDeliveries, len(b.entries))
	for checked := 0; checked < budget && len(b.entries) > 0; checked++ {
		if ctx.Err() != nil {
			return
		}
		if b.cursor >= len(b.entries) {
			b.cursor = 0
		}
		entry := &b.entries[b.cursor]
		if time.Now().Before(entry.retry.until) {
			b.cursor++
			continue
		}
		c, err := e.store.ClassifyRestartCandidate(ctx, entry.candidate)
		err = at("classify_restart_child", err)
		done := err == nil && (c.Case == conversation.RestartDelivered || c.Case == conversation.RestartNoDelivery)
		if err == nil && !done && c.Delivery == nil {
			e.log.Warn("restart result lacks parent selection", "receipt", true, "work_origin_id", safeID(entry.candidate.Origin), "effect", "no payer selected; child remains interrupted for operator review")
			if c.Case == conversation.RestartDecision || c.Case == conversation.RestartResult {
				err = e.captureRestartOutcomeForReview(ctx, c)
			} else {
				done = true
			}
		}
		if err == nil && !done && c.Delivery != nil {
			err = e.deliverRestarted(ctx, c, snapshot.Revision)
			done = err == nil && !c.ContinueOrigin
		}
		key := "restart:" + string(entry.candidate.Origin) + ":" + string(entry.candidate.ResultID)
		if err != nil {
			entry.retry = nextRestartRetry(entry.retry)
			e.notes.Fail(e.log, slog.LevelWarn, key, boundedError(err), "restarted child delivery held", "work_origin_id", safeID(entry.candidate.Origin), "result_id", safeID(c.ResultID), "cause", boundedError(err), "effect", "fresh evidence retried with backoff; uncertain activation is never replayed")
			b.cursor++
			continue
		}
		if done {
			e.notes.Recover(e.log, key, "restarted child delivery reconciled")
			e.log.Info("restart result reconciled", "receipt", true, "work_origin_id", safeID(entry.candidate.Origin), "result_id", safeID(c.ResultID), "disposition", c.Case, "remaining", len(b.entries)-1)
			b.entries = append(b.entries[:b.cursor], b.entries[b.cursor+1:]...)
		} else {
			b.cursor++
		}
	}
}
