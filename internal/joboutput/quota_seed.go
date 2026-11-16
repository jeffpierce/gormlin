package joboutput

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// seedStats is what one reading of the retained quota went through. A pass
// is read again when the retained jobs changed during it.
type seedStats struct {
	passes, jobs, logs int
	lines              int64
}

// EstablishQuota reads what the retained jobs have already reserved, once, at
// start and under ctx rather than under any job's deadline. The quota is then
// kept for the life of this process's jobs authority, so later captures
// reserve against it without reading every retained job again. A capture
// opened meanwhile waits for this reading instead of starting its own.
func (s *Store) EstablishQuota(ctx context.Context) error {
	if s == nil || s.rec == nil || s.files == nil || s.placement == nil {
		return outputErr(seam.CodeJobInvalid, "job output storage is unavailable")
	}
	quota, release, err := retainOutputQuota(s.placement.AuthorityID())
	if err != nil {
		return err
	}
	started := time.Now()
	var stats seedStats
	if err = s.seedQuota(ctx, quota, &stats); err != nil {
		release()
		return err
	}
	// The reference is kept on purpose. A charged command job cannot be
	// deleted and every capture reserves through this owner before it
	// appends, so the kept total never falls below what the retained jobs hold.
	quota.mu.Lock()
	bytes, chunks := quota.bytes, quota.chunks
	quota.mu.Unlock()
	s.log.Info("job output quota established", "receipt", true, "elapsed_ms", time.Since(started).Milliseconds(),
		"passes", stats.passes, "command_jobs", stats.jobs, "logs_read", stats.logs, "log_lines", stats.lines,
		"reserved_bytes", bytes, "reserved_chunks", chunks, "effect", "later captures reserve without re-reading retained jobs")
	return nil
}

// seedQuota reads what the retained jobs have already reserved, once per
// quota owner, so the global quota holds across restarts. Only the caller that
// does the reading reports its failure; a waiter that stops waiting does not
// end that reading.
func (s *Store) seedQuota(ctx context.Context, quota *quotaOwner, stats *seedStats) error {
	if stats == nil {
		stats = &seedStats{}
	}
	started, read := time.Now(), false
	err := quota.seed(ctx, func() (int64, int64, error) {
		read = true
		for {
			if err := ctx.Err(); err != nil {
				return 0, 0, err
			}
			*stats = seedStats{passes: stats.passes + 1}
			stamp := s.placement.RetainedStamp()
			if stamp.Epoch == "" {
				return 0, 0, outputErr(seam.CodeJobInvalid, "job output quota authority is unavailable")
			}
			bytes, chunks, err := s.rec.OutputReserved(ctx)
			var extraBytes, extraChunks int64
			if err == nil {
				extraBytes, extraChunks, err = s.unclosedReservations(ctx, stats)
			}
			if s.placement.RetainedStamp() != stamp {
				continue
			}
			if err != nil {
				return 0, 0, err
			}
			bytes, chunks = bytes+extraBytes, chunks+extraChunks
			return bytes, chunks, nil
		}
	})
	if err != nil && read {
		s.log.Warn("job output quota initialization failed", "cause", err.Error(), "elapsed_ms", time.Since(started).Milliseconds(),
			"passes", stats.passes, "command_jobs", stats.jobs, "logs_read", stats.logs,
			"effect", "new capture refused until retained quota can be established")
	} else if err != nil {
		s.log.Info("job output capture stopped waiting for the output quota", "receipt", true, "cause", err.Error(),
			"elapsed_ms", time.Since(started).Milliseconds(), "effect", "this capture was not opened; the quota reading continues")
	}
	return err
}
