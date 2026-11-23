package joboutput

import (
	"context"
	"encoding/json"
	"errors"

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
		unreadable := 0
		_, counts, scanErr := s.scan(ctx, commandJobKind, func(e jobfiles.RetainedEntry) error {
			if e.ID != "" {
				visited++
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
	if hasOutputReason(row.lossReasons, lossUnconfirmed) {
		// Charged before an uncertain append: the log is not inspected to lower it.
		return job, seedCounted, nil
	}
	lines, err := s.fromLog(ctx, record.JobTarget, &row)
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
