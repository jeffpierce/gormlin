package workexecution

import (
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/diag"
)

// reconcileWarnAfter is how many owed passes in a row fail before the one
// WARN that says reconciling keeps failing.
const reconcileWarnAfter = 3

// passFailures is the failing wait of the owed passes: the passes that failed
// since the steps that failed last worked, with the first and last cause.
// Only tick, on the loop goroutine, touches it.
type passFailures struct {
	count       int
	warned      bool
	first, last string
}

// passFailed logs one failed owed pass. Every step that fails arms its own
// retry (executor_reconcile.go: the configuration read and the enrolled-work
// page, the inbox activation with boot's queue restore), so a failed pass is
// no ERROR: it is one INFO line with its cause and will_retry=true, written at
// every level (diag.LogRetried). The wait failing reconcileWarnAfter passes in
// a row adds one WARN, at every level too (diag.LogRetryWarn), and no more
// until it ends, whatever the later causes. A pass whose only failure is a
// read of the inbox queue log is left to that read, which writes its own
// INFO, WARN and recovered receipt (conversation.InboxQueueReadError): it is
// not counted into the failing wait, so it writes no INFO, no WARN and, when
// the read works, no second recovered receipt; one DEBUG line says so. A pass
// that also failed another step counts as any failed pass.
func (e *Executor) passFailed(err error) {
	f := &e.failedPasses
	cause := boundedError(err)
	if inboxQueueReadOnly(err) {
		e.log.Debug("reconcile pass failed only at the inbox queue read; left to the queue log's own lines",
			"cause", cause, "failed_passes", f.count, diag.KeyWillRetry, true)
		return
	}
	f.count++
	f.last = cause
	if f.count == 1 {
		f.first = cause
	}
	args := []any{"cause", cause, "failed_passes", f.count,
		"effect", "work results and enrolled work wait; retried when the cause is due or a change arrives"}
	diag.LogRetried(e.log, "reconcile pass failed", args...)
	if !f.warned && f.count >= reconcileWarnAfter {
		f.warned = true
		diag.LogRetryWarn(e.log, "reconcile still failing", append(args, diag.KeyWillRetry, true, "first_cause", f.first)...)
	}
}

// passWorked ends the failing wait once a pass worked, no work or inbox step
// it retries is still failing and the last configuration read came back clean
// (a pass that ran other steps does not end it: an inbox-only pass reads no
// configuration, and a read that failed on a jobs or recovery pass armed only
// the recovery retry), with the recovered receipt at every level
// (diag.LogDurable).
func (e *Executor) passWorked() {
	f := &e.failedPasses
	if f.count == 0 {
		return
	}
	retrying, config := e.retry.failing(owed{work: true, inbox: true}), e.retry.configFailing()
	if retrying || config {
		e.log.Debug("reconcile pass worked; the failing wait goes on", "failed_passes", f.count,
			"work_or_inbox_retry_armed", retrying, "config_read_failing", config)
		return
	}
	diag.LogDurable(e.log, "reconcile recovered", "receipt", true, "failed_passes", f.count, "warned", f.warned,
		"first_cause", f.first, "last_cause", f.last)
	*f = passFailures{}
}

// inboxQueueReadOnly reports whether every failure err joins is a failed read
// of the inbox queue log.
func inboxQueueReadOnly(err error) bool {
	switch e := err.(type) {
	case nil:
		return false
	case *conversation.InboxQueueReadError:
		return true
	case interface{ Unwrap() []error }:
		seen := false
		for _, child := range e.Unwrap() {
			if child == nil {
				continue
			}
			if !inboxQueueReadOnly(child) {
				return false
			}
			seen = true
		}
		return seen
	case interface{ Unwrap() error }:
		return inboxQueueReadOnly(e.Unwrap())
	}
	return false
}
