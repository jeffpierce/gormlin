package joboutput

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	// coverageRecordEvery bounds how often a running capture rewrites its job
	// envelope. Nothing reads the envelope's coverage per chunk: a live capture
	// answers from memory (inspect), and recovery of a capture whose process
	// died reads its log. The envelope is written when the
	// capture opens, at its first chunk (marking the tail unconfirmed, so a
	// crash is recognised), at most this often after that, and at the end.
	coverageRecordEvery = 2 * time.Second
	// maxUnconfirmedChunks bounds the chunks kept for a readback at the end.
	maxUnconfirmedChunks = 8
)

// publishChunk appends one chunk to the job's log, or records why it was not
// retained. The only bound is the job's own (seam.JobOutputPerJobBytes, with
// each chunk charged its data plus seam.JobOutputChunkOverheadBytes): past it
// the chunk becomes a gap, the event is logged and the new loss reason is
// recorded in the job file. There is no bound shared between
// jobs: what earlier jobs kept never costs a new job its output. An append whose
// result is unknown never stops later chunks: the log cuts a torn tail before
// every append, so output keeps flowing and the chunk is read back at the end.
func (c *capture) publishChunk(chunk outputChunk) error {
	s := c.store
	n := int64(len(chunk.data))
	appended := false
	// Registered first so it runs last: after the output owner and append locks are released.
	defer func() {
		if appended {
			c.outputAppended()
		}
	}()
	c.mu.Lock()
	charge := n + seam.JobOutputChunkOverheadBytes
	if c.row.reservedBytes+charge > seam.JobOutputPerJobBytes {
		c.gapAndUnlock(chunk, lossJobQuota)
		return nil
	}
	c.row.reservedBytes, c.row.reservedChunks = c.row.reservedBytes+charge, c.row.reservedChunks+1
	c.uncertainBefore = c.row.unobservedTail
	c.row.unobservedTail = true
	c.row.addReason(lossUnconfirmed)
	reservation := c.row.coverage()
	record := c.lastRecorded.IsZero() || time.Since(c.lastRecorded) >= coverageRecordEvery
	if record {
		c.lastRecorded = time.Now()
	}
	c.mu.Unlock()
	ctx := context.Background()
	finish, err := s.beginOutputOwner(ctx, c.target)
	if err != nil {
		c.failBeforeAppend(chunk)
		return err
	}
	defer finish()

	// Reserve in the existing envelope before any append can have an effect:
	// the first chunk, then at most once per coverageRecordEvery.
	if record {
		if err := s.rec.RecordOutput(ctx, c.target, reservation); err != nil {
			c.mu.Lock()
			c.lastRecorded = time.Time{} // the next chunk tries again
			c.mu.Unlock()
			c.failBeforeAppend(chunk)
			return err
		}
	}
	finishAppend, err := beginOutputAppend(ctx, s.placement.AuthorityID(), c.target)
	if err != nil {
		c.failBeforeAppend(chunk)
		return err
	}
	defer finishAppend()
	path, finishMutation, err := s.placement.BeginSidecarMutation(ctx, string(c.target.JobID), jobfiles.LogExt)
	if err != nil {
		c.failBeforeAppend(chunk)
		return err
	}
	defer finishMutation()
	if s.appendLine == nil {
		c.failBeforeAppend(chunk)
		return outputErr(seam.CodeJobInvalid, "job output appender is unavailable")
	}
	err = s.appendLine(path, logLine{Start: chunk.start, End: chunk.start + n, Source: chunk.source, Data: chunk.data})
	if err != nil {
		c.holdUnconfirmed(chunk, err)
		return nil
	}
	c.mu.Lock()
	c.clearAttemptLocked()
	c.row.durableThrough = max(c.row.durableThrough, chunk.start+n)
	c.row.retainedBytes += n
	c.mu.Unlock()
	appended = true
	return nil
}

// The caller proves no output append was entered on this path.
func (c *capture) failBeforeAppend(chunk outputChunk) {
	c.mu.Lock()
	c.clearAttemptLocked()
	c.gapAndUnlock(chunk, lossPublication)
}

func (c *capture) clearAttemptLocked() {
	c.row.unobservedTail = c.uncertainBefore
	if len(c.unconfirmed) == 0 {
		c.row.removeReason(lossUnconfirmed)
	}
}

// holdUnconfirmed keeps a chunk whose append returned err for the readback at
// the end of the job. The chunk stays reserved and flagged unconfirmed; later
// chunks are appended as usual. One WARN per job carries the cause.
func (c *capture) holdUnconfirmed(chunk outputChunk, err error) {
	chunk.data = append([]byte(nil), chunk.data...)
	c.mu.Lock()
	c.unconfirmedTotal++
	first := c.unconfirmedTotal == 1
	if len(c.unconfirmed) < maxUnconfirmedChunks {
		c.unconfirmed = append(c.unconfirmed, chunk)
	}
	c.mu.Unlock()
	if first {
		c.store.log.Warn("job output append unconfirmed", "job_id", c.target.JobID, "job_attempt_id", c.target.JobAttemptID,
			"start", chunk.start, "bytes", len(chunk.data), "cause", err.Error(),
			"effect", "later output keeps appending; this chunk is read back when the job ends and stays flagged publication_unconfirmed if it cannot be confirmed; no further warnings for this job")
	}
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
			"reserved_chunks", coverage.ReservedChunks, "limit_bytes", seam.JobOutputPerJobBytes, "chunk_overhead_bytes", seam.JobOutputChunkOverheadBytes,
			"decision", "recorded_in_job_file", "effect", "job output has a gap")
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
	if !persistenceFailed && len(c.unconfirmed) == 0 && c.observedThrough > row.durableThrough {
		row.durableThrough = c.observedThrough
	}
	row.droppedBytes += c.droppedBytes
	for reason := range c.lossReasons {
		row.addReason(reason)
	}
	row.closed, row.drainComplete = true, c.finishDrain
	row.unobservedTail = row.unobservedTail || !c.finishDrain || persistenceFailed
	if persistenceFailed && len(c.unconfirmed) == 0 {
		row.addReason(lossPublication)
	}
	if row.unobservedTail {
		row.addReason(lossUnobservedTail)
	}
	coverage := row.coverage()
	c.finishCoverage = coverage
	c.mu.Unlock()
	return c.persistFinal(context.Background())
}

// persistFinal retries only the immutable final coverage, never publication or
// merging producer counters. Failed persistence keeps the capture reachable.
func (c *capture) persistFinal(ctx context.Context) (seam.JobOutputCoverage, error) {
	c.finalizeMu.Lock()
	defer c.finalizeMu.Unlock()
	c.mu.Lock()
	coverage := c.finishCoverage
	c.mu.Unlock()
	if c.finalized {
		return coverage, nil
	}
	err := c.store.rec.RecordOutput(ctx, c.target, coverage)
	if err == nil {
		c.finalized = true
		c.stopOutputPushes()
		c.store.mu.Lock()
		delete(c.store.live, c.target)
		c.store.mu.Unlock()
		if c.ownerDone != nil {
			c.ownerDone()
			c.ownerDone = nil
		}
	}
	return coverage, err
}
