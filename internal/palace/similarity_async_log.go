package palace

// similarity_async_log.go - the background build's observability, split from
// similarity_async.go for the 300-line limit: the degraded-read receipt, the
// INFO progress line of a long build, and the typed refusal of a failed one.

import (
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// degradedRead logs a read answered without waiting for the build and returns
// its typed degraded state.
func (p *SimilarityProjection) degradedRead(job *similarityJob, reader, answer string) *seam.PalaceSimilarityDegradation {
	d := job.degradation(answer)
	p.diagnostic("info", "degraded_read", job.database, Generation{Database: job.database}, job.started, "degraded", job.cause,
		"operation_id", job.operationID, "reader", reader, "phase", d.Phase, "rows_done", d.RowsDone, "rows_total", d.RowsTotal,
		"percent", d.Percent, "answer", answer, "waited_ms", similarityReadWait.Milliseconds())
	return d
}

// logJobProgress writes one INFO progress line per similarityProgressEvery
// while the job runs; the returned func stops it.
func (p *SimilarityProjection) logJobProgress(job *similarityJob) func() {
	stop := make(chan struct{})
	go func() {
		ticker := time.NewTicker(similarityProgressEvery)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				d := job.degradation("")
				p.diagnostic("info", "projection_build", job.database, Generation{Database: job.database}, job.started, "progress", "",
					"operation_id", job.operationID, "rebuild_cause", job.cause, "phase", d.Phase,
					"rows_done", d.RowsDone, "rows_total", d.RowsTotal, "percent", d.Percent)
			}
		}
	}()
	return func() { close(stop) }
}

// buildFailure is the typed refusal a read returns when the build it waited
// for failed: the cause the retained failure and the next read's degradation
// report (similarityErrorCause: the typed cause, else similarity_unavailable).
// A build cancelled under the read is not the read's own cancellation (diag
// takes context_cancelled for that), so it keeps projection_unavailable.
func similarityBuildFailed(job *similarityJob) error {
	cause := similarityErrorCause(job.err)
	if cause == "context_cancelled" {
		cause = CauseProjectionUnavailable
	}
	return projectionUnavailable(fmt.Sprintf("The Palace similarity build %s failed: %v", job.operationID, job.err), cause)
}
