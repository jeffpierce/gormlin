package joboutput

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const commandJobKind = "command"

// seedJob is what one retained command job holds against the global quota.
type seedJob struct{ bytes, chunks int64 }

// scanRetainedFunc is jobfiles.Store.ScanRetainedKind; tests replace it.
type scanRetainedFunc func(context.Context, string, func(jobfiles.RetainedEntry) error) (jobfiles.RetainedStamp, jobfiles.RetainedScanCounts, error)

type seedOutcome int

const (
	seedCounted seedOutcome = iota
	seedUndecodable
	seedOwn // opened by this process: its captures count themselves as they reserve
)

// readRetained reads what the retained command jobs hold, in one pass.
//
// A write to any envelope moves the jobs stamp and makes the scan report
// ErrRetainedChanged after it has visited everything. That is not a reason to
// read again: goal, DAG and child writes do not touch command output, and this
// process's own output publishes (every chunk rewrites its command job) are
// already in the running counter, because jobs opened here are skipped. A job
// left by an earlier process is not written while it is read. So a complete
// visit is accepted whatever the stamp did. Only a visit that ended early
// (a file moved or vanished between listing and reading) is read again, at
// most maxSeedPasses times, and each such restart is logged with its cause.
func (s *Store) readRetained(ctx context.Context, quota *quotaOwner, stats *seedStats) (map[string]seedJob, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		stats.passes++
		cur, visited := make(map[string]seedJob), 0
		unreadable, archivedSkipped := 0, 0
		_, counts, scanErr := s.scan(ctx, commandJobKind, func(e jobfiles.RetainedEntry) error {
			if e.ID != "" {
				visited++
			}
			if time.Since(stats.progressAt) >= seedProgressEvery {
				stats.progressAt = time.Now()
				s.log.Info("job output quota reading in progress", "pass", stats.passes, "visited", visited, "logs_read", stats.logs,
					"counted_from_job_file", stats.fromRecord, "log_read_ms", stats.logTime.Milliseconds(), "effect", "captures are not waiting for this")
			}
			if e.Problem != "" {
				unreadable++
				s.log.Warn("job output quota skipped an unreadable retained job", "job_id", e.ID, "problem", string(e.Problem),
					"cause", errText(e.Err), "effect", "its reservation, if any, is not counted")
				return nil
			}
			if e.Job.Kind != commandJobKind {
				return nil
			}
			if e.Archived {
				// The quota bounds the output the hot directory retains. Archived output is bounded by the
				// storage delete policy (Admin > Storage), so it is not counted here.
				archivedSkipped++
				return nil
			}
			job, outcome, err := s.seedJobOf(ctx, quota, e, stats)
			switch {
			case err != nil:
				return err
			case outcome == seedCounted:
				cur[e.ID] = job
			case outcome == seedUndecodable:
				unreadable++
			}
			return nil
		})
		moved := errors.Is(scanErr, jobfiles.ErrRetainedChanged) || counts.StampMoved
		if scanErr != nil && !moved {
			return nil, scanErr
		}
		if moved && visited < counts.Listed {
			if stats.passes >= maxSeedPasses {
				return nil, errors.New("retained jobs kept moving while they were listed")
			}
			stats.restart("retained_listing_changed")
			s.log.Info("job output quota reading restarted", "pass", stats.passes, "cause", "retained_listing_changed",
				"visited", visited, "listed", counts.Listed, "effect", "the listing is read again")
			continue
		}
		stats.jobs, stats.unreadable, stats.stampMoved = len(cur), unreadable, moved
		if archivedSkipped > 0 {
			s.log.Info("job output quota left out archived command jobs", "module", "jobs", "archived_skipped", archivedSkipped, "counted", len(cur),
				"effect", "archived output is bounded by the storage delete policy, not by this quota")
		}
		return cur, nil
	}
}

// seedJobOf decodes one command entry and adds what its log holds beyond the
// coverage recorded in the job file.
func (s *Store) seedJobOf(ctx context.Context, quota *quotaOwner, e jobfiles.RetainedEntry, stats *seedStats) (seedJob, seedOutcome, error) {
	var body struct {
		Record seam.JobRecord `json:"record"`
	}
	if err := json.Unmarshal(e.Job.Body, &body); err != nil || string(body.Record.JobID) != e.ID || body.Record.JobAttemptID == "" {
		s.log.Warn("job output quota skipped an undecodable command job", "job_id", e.ID, "cause", errText(err),
			"effect", "its reservation, if any, is not counted")
		return seedJob{}, seedUndecodable, nil
	}
	record := body.Record
	if quota.isMine(record.JobID) {
		return seedJob{}, seedOwn, nil
	}
	coverage := seam.JobOutputCoverage{JobTarget: record.JobTarget}
	if record.Output != nil {
		coverage = *record.Output
	}
	job := seedJob{bytes: max(coverage.ReservedBytes, 0), chunks: max(coverage.ReservedChunks, 0)}
	row := rowFromCoverage(coverage)
	if record.Output == nil || record.Output.Closed || hasOutputReason(row.lossReasons, lossUnconfirmed) {
		// A closed capture's totals were recorded when it finished, and its
		// reservation is never below what its log holds, so the job file alone
		// counts it: no log is opened. A capture never opened has no log. One
		// charged before an uncertain append is not inspected to lower it.
		stats.fromRecord++
		return job, seedCounted, nil
	}
	// Only a capture that never closed (its process died) needs its log: the
	// job file's totals were written only at its first loss.
	began := time.Now()
	lines, err := s.fromLogUnowned(ctx, record.JobTarget, &row)
	stats.logTime += time.Since(began)
	if quota.isMine(record.JobID) {
		return seedJob{}, seedOwn, nil // opened here while its log was read: it counts itself
	}
	if err != nil {
		if ctx.Err() != nil {
			return seedJob{}, seedUndecodable, ctx.Err()
		}
		s.log.Warn("job output quota could not read a retained log", "job_id", e.ID, "cause", err.Error(),
			"effect", "only the reservation recorded in the job file is counted")
		return job, seedCounted, nil
	}
	stats.logs, stats.lines = stats.logs+1, stats.lines+lines
	job.bytes += row.reservedBytes - coverage.ReservedBytes
	job.chunks += row.reservedChunks - coverage.ReservedChunks
	return job, seedCounted, nil
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
