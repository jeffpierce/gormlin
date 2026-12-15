package conversation

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/diag"
)

// inboxQueueReadWarnAfter is how many reads of the inbox queue log in a row
// fail before the one WARN that says it keeps failing.
const inboxQueueReadWarnAfter = 3

// InboxQueueReadError is the failed read of the inbox queue log that
// RestoreDurableInbox returns. The read already wrote it as a retried failure
// with its own start-failing WARN and recovered receipt (readFailedLocked,
// readWorkedLocked), so the work executor, which retries the restore, writes
// no INFO, WARN or recovered receipt of its own for it (one DEBUG line).
type InboxQueueReadError struct{ Err error }

func (e *InboxQueueReadError) Error() string { return "read inbox queue log: " + e.Err.Error() }
func (e *InboxQueueReadError) Unwrap() error { return e.Err }

// readFailedLocked logs one failed read of the inbox queue log. Nothing gives
// up on it: the next inbox queue call reads the file again, and the work
// executor retries boot's inbox restore at 2, 4, 8, 16 s and on, up to once a
// minute, until a read works (RestoreDurableInbox). So a failed read is no
// ERROR: each is one INFO line with its cause and will_retry=true, written at
// every level (diag.LogRetried), and the read failing inboxQueueReadWarnAfter
// times in a row adds one WARN besides that line, written at every level too
// (diag.LogRetryWarn). The caller holds q.mu.
func (q *inboxQueueLog) readFailedLocked(during string, err error) {
	q.failedReads++
	q.lastReadCause = err.Error()
	if q.failedReads == 1 {
		q.firstReadCause = q.lastReadCause
	}
	args := []any{"module", "conversation", "path", q.path, "during", during, "cause", q.lastReadCause,
		"failed_reads", q.failedReads, "effect", "messages queued before this start are not put back yet; the next inbox queue call and the inbox restore's retry read the file again"}
	diag.LogRetried(slog.Default(), "conversation.inbox.queue_read_failed", args...)
	if q.failedReads == inboxQueueReadWarnAfter {
		diag.LogRetryWarn(slog.Default(), "conversation.inbox.queue_read_still_failing",
			append(args, diag.KeyWillRetry, true, "first_cause", q.firstReadCause)...)
	}
}

// readWorkedLocked writes, when the inbox queue log is read after reads that
// failed, the recovered receipt with the first and last cause, at every level
// (diag.LogDurable), so a failure that was retried until it cleared reaches
// the retained log at the WARN default too. The caller holds q.mu.
func (q *inboxQueueLog) readWorkedLocked(during string) {
	if q.failedReads == 0 {
		return
	}
	diag.LogDurable(slog.Default(), "conversation.inbox.queue_read_recovered", "module", "conversation", "receipt", true, "path", q.path,
		"during", during, "failed_reads", q.failedReads, "first_cause", q.firstReadCause, "last_cause", q.lastReadCause)
	q.failedReads, q.firstReadCause, q.lastReadCause = 0, "", ""
}
