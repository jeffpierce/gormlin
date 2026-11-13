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
func (l *Lanes) reportHold(which seam.AdmissionLane, j laneJob, startedAt time.Time, waits *depwait.Recorder) {
	held := time.Since(startedAt)
	if held < laneHoldReceipt {
		return
	}
	ln := l.laneFor(which)
	behind := 0
	if ln != nil {
		behind = l.depth(ln)
	}
	waitedOn := waits.Summary()
	if waitedOn == "" {
		waitedOn = "no reported dependency"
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
	if held >= laneHoldWarn {
		l.log.Warn("bridge: lane held", attrs...)
		return
	}
	l.log.Info("bridge: lane held", attrs...)
}
