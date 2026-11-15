package joboutput

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

var errOutputUnconfirmed = errors.New("job output append is unconfirmed")

// publishChunk appends one chunk to the job's log, or records why it was not
// retained. A quota is a declared bound: the chunk becomes a gap, the event is
// logged and the new loss reason is recorded in the job file.
func (c *capture) publishChunk(chunk outputChunk) error {
	s := c.store
	n := int64(len(chunk.data))
	c.mu.Lock()
	if c.uncertain != nil {
		c.row.droppedBytes += n // This later chunk never entered I/O.
		c.row.addReason(lossPublication)
		c.mu.Unlock()
		return nil
	}
	if c.row.reservedBytes+n > seam.JobOutputPerJobBytes || c.row.reservedChunks+1 > seam.JobOutputPerJobChunks {
		c.gapAndUnlock(chunk, lossJobQuota)
		return nil
	}
	if !c.quota.reserve(n) {
		c.gapAndUnlock(chunk, lossGlobalQuota)
		return nil
	}
	c.row.reservedBytes, c.row.reservedChunks = c.row.reservedBytes+n, c.row.reservedChunks+1
	frozen := chunk
	frozen.data = append([]byte(nil), chunk.data...)
	c.uncertain, c.uncertainBefore = &frozen, c.row.unobservedTail
	c.row.unobservedTail = true
	c.row.addReason(lossUnconfirmed)
	reservation := c.row.coverage()
	c.mu.Unlock()
	ctx := context.Background()
	finish, err := s.beginOutputOwner(ctx, c.target)
	if err != nil {
		c.failBeforeAppend(chunk)
		return err
	}
	defer finish()

	// Reserve in the existing envelope before any append can have an effect.
	if err := s.rec.RecordOutput(ctx, c.target, reservation); err != nil {
		c.failBeforeAppend(chunk)
		return err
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
	// Placement admission alone does not authorize another job attempt.
	if _, err = s.jobs.Get(ctx, c.target); err != nil {
		c.failBeforeAppend(chunk)
		return err
	}
	if s.appendLine == nil {
		c.failBeforeAppend(chunk)
		return outputErr(seam.CodeJobInvalid, "job output appender is unavailable")
	}
	err = s.appendLine(path, logLine{Start: chunk.start, End: chunk.start + n, Source: chunk.source, Data: chunk.data})
	if err != nil {
		if confirmErr := s.confirmOutputChunkAt(path, chunk); confirmErr != nil {
			s.log.Error("job output append unconfirmed", "job_id", c.target.JobID, "path", path,
				"start", chunk.start, "bytes", n, "error", err.Error(), "cause", confirmErr.Error(), "effect", "output tail remains unknown; no second append")
			return fmt.Errorf("%w: %v", errOutputUnconfirmed, err)
		}
	}
	c.mu.Lock()
	c.clearAttemptLocked()
	c.row.durableThrough = max(c.row.durableThrough, chunk.start+n)
	c.row.retainedBytes += n
	c.mu.Unlock()
	return nil
}

// The caller proves no output append was entered on this path.
func (c *capture) failBeforeAppend(chunk outputChunk) {
	c.mu.Lock()
	c.clearAttemptLocked()
	c.gapAndUnlock(chunk, lossPublication)
}

func (c *capture) clearAttemptLocked() {
	c.uncertain = nil
	c.row.unobservedTail = c.uncertainBefore
	c.row.removeReason(lossUnconfirmed)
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
	if !persistenceFailed && c.uncertain == nil && c.observedThrough > row.durableThrough {
		row.durableThrough = c.observedThrough
	}
	row.droppedBytes += c.droppedBytes
	for reason := range c.lossReasons {
		row.addReason(reason)
	}
	row.closed, row.drainComplete = true, c.finishDrain
	row.unobservedTail = row.unobservedTail || !c.finishDrain || persistenceFailed
	if persistenceFailed && c.uncertain == nil {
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
	confirmErr := c.reconcileUncertain(ctx)
	c.mu.Lock()
	coverage := c.finishCoverage
	c.mu.Unlock()
	if c.finalized {
		return coverage, nil
	}
	err := c.store.rec.RecordOutput(ctx, c.target, coverage)
	if err == nil && confirmErr == nil {
		c.finalized = true
		c.store.mu.Lock()
		delete(c.store.live, c.target)
		c.store.mu.Unlock()
		if c.ownerDone != nil {
			c.ownerDone()
			c.ownerDone = nil
		}
	}
	return coverage, errors.Join(err, confirmErr)
}
