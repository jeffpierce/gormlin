package joboutput

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	// maxSeedPasses bounds one reading of retained jobs; a pass after the first
	// happens only when the listing changed while it was read.
	maxSeedPasses = 6
	seedRetryMin  = 15 * time.Second
	seedRetryMax  = 5 * time.Minute
)

// seedStats is what one reading of the retained quota went through.
type seedStats struct {
	passes, jobs, logs, unreadable int
	lines                          int64
	stampMoved                     bool
	causes                         map[string]int
}

func (st *seedStats) restart(cause string) {
	if st.causes == nil {
		st.causes = make(map[string]int)
	}
	st.causes[cause]++
}

func (st *seedStats) restarts() int {
	n := 0
	for _, c := range st.causes {
		n += c
	}
	return n
}

func (st *seedStats) causeText() string {
	if len(st.causes) == 0 {
		return "none"
	}
	parts := make([]string, 0, len(st.causes))
	for cause, n := range st.causes {
		parts = append(parts, fmt.Sprintf("%s=%d", cause, n))
	}
	return strings.Join(parts, " ")
}

// EstablishQuota reads, in the background and under ctx, what the retained
// command jobs already reserved, and adds it to the total this process keeps.
// It never gates a capture: a capture opened meanwhile reserves against the
// total so far. A reading that fails is logged and tried again after a
// growing pause until ctx ends, never by refusing a capture.
func (s *Store) EstablishQuota(ctx context.Context) error {
	if s == nil || s.rec == nil || s.files == nil || s.placement == nil || s.scan == nil {
		return outputErr(seam.CodeJobInvalid, "job output storage is unavailable")
	}
	quota, release, err := retainOutputQuota(s.placement.AuthorityID())
	if err != nil {
		return err
	}
	if !quota.beginReading() {
		release()
		return nil
	}
	defer quota.endReading()
	started, delay := time.Now(), seedRetryMin
	for {
		var stats seedStats
		found, err := s.readRetained(ctx, quota, &stats)
		if err == nil {
			s.landQuota(quota, found, &stats, time.Since(started))
			// The reference is kept on purpose: the kept total never falls
			// below what the retained jobs hold, because a charged command
			// job cannot be deleted.
			return nil
		}
		if ctx.Err() != nil {
			release()
			return ctx.Err()
		}
		s.log.Warn("job output quota reading failed", "cause", err.Error(), "elapsed_ms", time.Since(started).Milliseconds(),
			"passes", stats.passes, "retry_in_s", int(delay.Seconds()),
			"effect", "captures keep opening and reserve against the total so far; retained output is not counted until the reading succeeds")
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			release()
			return ctx.Err()
		}
		delay = min(delay*2, seedRetryMax)
	}
}

func (s *Store) landQuota(quota *quotaOwner, found map[string]seedJob, stats *seedStats, elapsed time.Duration) {
	bytes, chunks := quota.land(found)
	s.log.Info("job output quota established", "elapsed_ms", elapsed.Milliseconds(), "passes", stats.passes,
		"restarts", stats.restarts(), "restart_causes", stats.causeText(), "jobs_written_during_reading", stats.stampMoved, "command_jobs", stats.jobs,
		"logs_read", stats.logs, "log_lines", stats.lines, "unreadable", stats.unreadable,
		"reserved_bytes", bytes, "reserved_chunks", chunks, "effect", "retained output is counted; captures reserve against the kept total")
	if bytes >= seam.JobOutputTotalBytes || chunks >= seam.JobOutputTotalChunks {
		s.log.Warn("job output quota exceeded by retained output", "reserved_bytes", bytes, "limit_bytes", seam.JobOutputTotalBytes,
			"reserved_chunks", chunks, "limit_chunks", seam.JobOutputTotalChunks,
			"effect", "new output is dropped as a global_quota gap until retained command jobs are deleted")
	}
}
