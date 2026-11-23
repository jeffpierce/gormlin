package bridge

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/depwait"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A page read on a lane drainer is meant to answer from host-held state in
// milliseconds; every request queued behind it waits for as long as it runs.
// A job that holds its drainer this long is reported without any debug module,
// and as a warning once it is long enough to cost the page a visible wait.
const (
	laneHoldReceipt = 500 * time.Millisecond
	laneHoldWarn    = 2 * time.Second
)

// reportHold is the one receipt of a drainer job that held its lane: which
// request (schema, correlation id), how long it waited and ran, how many
// requests were queued behind it when it finished, and the slow calls it made
// (depwait), so a stalled page read is explained by the log alone.
func (l *Lanes) reportHold(which seam.AdmissionLane, j laneJob, startedAt time.Time, waits *depwait.Recorder, watch *holdWatch) {
	held := time.Since(startedAt)
	if held < laneHoldReceipt {
		return
	}
	ln := l.laneFor(which)
	behind := 0
	if ln != nil {
		behind = l.depth(ln)
	}
	// What the handler reported, else where it stood once the hold reached
	// laneHoldReceipt (the lock or channel it was blocked on, by function).
	blockedAt := watch.at()
	waitedOn := waits.Summary()
	if waitedOn == "" {
		waitedOn = blockedAt
	}
	if waitedOn == "" {
		waitedOn = "its own work; the handler reported no stage or call"
	}
	schema := j.schema
	if schema == "" {
		schema = "unrecorded"
	}
	attrs := []any{seam.LogKeyModule, string(seam.ModuleBridge), "receipt", true, "lane", string(which),
		"schema", schema, "correlation_id", j.corr, "request_module", j.logModule(),
		"handler_ms", held.Milliseconds(), "wait_ms", startedAt.Sub(j.enqueuedAt).Milliseconds(),
		"queued_behind", behind, "waited_on", waitedOn,
		"effect", "every request queued on this lane, page reads and UI receipts included, waited for this job"}
	if blockedAt != "" && blockedAt != waitedOn {
		attrs = append(attrs, "blocked_at", blockedAt)
	}
	if held >= laneHoldWarn {
		l.log.Warn("bridge: lane held", attrs...)
		return
	}
	l.log.Info("bridge: lane held", attrs...)
}

// reportRecoveryServe is the receipt of a recovery-submitted job (Stop, Send
// now, live control, hydrate) that took laneHoldReceipt or longer to serve.
// It holds no drainer, so nobody queues behind it; the receipt exists so the
// operator's slow control press is explained by the log: which request, how
// long it waited for its goroutine and how long it ran.
func (l *Lanes) reportRecoveryServe(which seam.AdmissionLane, j laneJob, serveStart time.Time) {
	served := time.Since(serveStart)
	if served < laneHoldReceipt {
		return
	}
	schema := j.schema
	if schema == "" {
		schema = "unrecorded"
	}
	attrs := []any{seam.LogKeyModule, string(seam.ModuleBridge), "receipt", true, "lane", string(which),
		"schema", schema, "correlation_id", j.corr, "queue_ms", serveStart.Sub(j.enqueuedAt).Milliseconds(),
		"serve_ms", served.Milliseconds(), "effect", "this request ran beside the lane drainer; no other request waited for it"}
	// Only a control press is a warning: a slow catalog read or archive that
	// waits for a running reply is long by design.
	if served >= laneHoldWarn && (schema == SchemaConversationStop || schema == SchemaInboxSubmit) {
		l.log.Warn("bridge: recovery job slow", attrs...)
		return
	}
	l.log.Info("bridge: recovery job slow", attrs...)
}
