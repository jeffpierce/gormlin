package joboutput

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// publishChunk appends one chunk to the job's log, or records why it was not
// retained. A quota is a declared bound: the chunk becomes a gap, the event is
// logged and the new loss reason is recorded in the job file.
func (c *capture) publishChunk(chunk outputChunk) error {
	s := c.store
	n := int64(len(chunk.data))
	c.mu.Lock()
	if c.row.reservedBytes+n > seam.JobOutputPerJobBytes || c.row.reservedChunks+1 > seam.JobOutputPerJobChunks {
		c.gapAndUnlock(chunk, lossJobQuota)
		return nil
	}
	s.mu.Lock()
	if s.globalBytes+n > seam.JobOutputTotalBytes || s.globalChunks+1 > seam.JobOutputTotalChunks {
		s.mu.Unlock()
		c.gapAndUnlock(chunk, lossGlobalQuota)
		return nil
	}
	s.globalBytes, s.globalChunks = s.globalBytes+n, s.globalChunks+1
	s.mu.Unlock()
	c.row.reservedBytes, c.row.reservedChunks = c.row.reservedBytes+n, c.row.reservedChunks+1
	c.mu.Unlock()

	path := logPath(c.target)
	err := s.files.AppendJSONL(path, logLine{Start: chunk.start, End: chunk.start + n, Source: chunk.source, Data: chunk.data})
	if err != nil {
		s.log.Error("job output append failed", "job_id", c.target.JobID, "path", path,
			"start", chunk.start, "bytes", n, "decision", "chunk_dropped", "error", err.Error(), "effect", "output chunk lost")
		c.mu.Lock()
		c.gapAndUnlock(chunk, lossPublication)
		return err
	}
	c.mu.Lock()
	c.row.durableThrough = max(c.row.durableThrough, chunk.start+n)
	c.row.retainedBytes += n
	c.mu.Unlock()
	return nil
}

// gapAndUnlock counts chunk as a dropped gap for reason and releases c.mu. A
// reason seen for the first time is logged and recorded in the job file.
func (c *capture) gapAndUnlock(chunk outputChunk, reason string) {
	n := int64(len(chunk.data))
	c.row.durableThrough = max(c.row.durableThrough, chunk.start+n)
	c.row.droppedBytes += n
	isNew := c.row.addReason(reason)
	coverage := c.row.coverage()
	c.mu.Unlock()
	if isNew {
		c.store.log.Warn("job output loss", "job_id", c.target.JobID, "job_attempt_id", c.target.JobAttemptID,
			"reason", reason, "retained_bytes", coverage.RetainedBytes, "reserved_bytes", coverage.ReservedBytes,
			"reserved_chunks", coverage.ReservedChunks, "decision", "recorded_in_job_file", "effect", "job output has a gap")
		if err := c.store.rec.RecordOutput(context.Background(), c.target, coverage); err != nil {
			c.store.log.Error("job output loss not recorded", "job_id", c.target.JobID, "reason", reason, "error", err.Error(), "effect", "output gap missing from the job file")
		}
	}
}

// finishCapture closes the capture: the producer-side counts merge into the
// coverage and the final coverage is recorded in the job file.
func (c *capture) finishCapture(persistenceFailed bool) (seam.JobOutputCoverage, error) {
	c.mu.Lock()
	row := &c.row
	if !persistenceFailed && c.observedThrough > row.durableThrough {
		row.durableThrough = c.observedThrough
	}
	row.droppedBytes += c.droppedBytes
	for reason := range c.lossReasons {
		row.addReason(reason)
	}
	row.closed, row.drainComplete = true, c.finishDrain
	row.unobservedTail = row.unobservedTail || !c.finishDrain || persistenceFailed
	if persistenceFailed {
		row.addReason(lossPublication)
	}
	if row.unobservedTail {
		row.addReason(lossUnobservedTail)
	}
	coverage := row.coverage()
	c.mu.Unlock()
	err := c.store.rec.RecordOutput(context.Background(), c.target, coverage)
	c.store.mu.Lock()
	delete(c.store.live, c.target)
	c.store.mu.Unlock()
	return coverage, err
}
