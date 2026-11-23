package joboutput

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// fromLog raises row's retained, durable and reserved totals to what
// jobs/<job_id>.log actually holds. The log is the authority for a capture
// that never closed, because the job file's totals are written only on first
// loss, at finish and at abandon. It returns the number of lines read.
func (s *Store) fromLog(ctx context.Context, target seam.JobTarget, row *captureRow) (int64, error) {
	return s.totalsFromLog(ctx, target, row, s.readRetainedLog)
}

// fromLogUnowned is fromLog for the quota reading of retained jobs that no
// capture of this process owns: it takes no job owner registration and does
// not re-read the job file, so thousands of retained jobs cost one file open
// each and contend with nothing a launch needs.
func (s *Store) fromLogUnowned(ctx context.Context, target seam.JobTarget, row *captureRow) (int64, error) {
	return s.totalsFromLog(ctx, target, row, func(_ context.Context, target seam.JobTarget, required bool, visit func([]byte) error) error {
		rel, err := s.rec.OutputLogPath(target)
		if err != nil {
			return err
		}
		return s.readLogAt(rel, required, visit)
	})
}

type logReader func(context.Context, seam.JobTarget, bool, func([]byte) error) error

func (s *Store) totalsFromLog(ctx context.Context, target seam.JobTarget, row *captureRow, read logReader) (int64, error) {
	if row.target != target || row.reservedBytes < 0 || row.reservedChunks < 0 || row.retainedBytes < 0 || row.droppedBytes < 0 || row.durableThrough < 0 || row.reservedBytes > seam.JobOutputPerJobBytes || row.reservedChunks > seam.JobOutputPerJobChunks {
		return 0, outputErr(seam.CodeJobInvalid, "retained output coverage is invalid")
	}
	var lines, retained, through int64
	err := read(ctx, target, row.retainedBytes > 0, func(raw []byte) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		var line logLine
		if err := decodeLine(raw, &line); err != nil {
			return err
		}
		if line.Start < through || line.End <= line.Start || int64(len(line.Data)) != line.End-line.Start || (line.Source != seam.JobStdout && line.Source != seam.JobStderr) {
			return fmt.Errorf("job %s output log coverage is invalid", target.JobID)
		}
		lines++
		retained += line.End - line.Start
		if lines > seam.JobOutputPerJobChunks || retained > seam.JobOutputPerJobBytes {
			return fmt.Errorf("job %s retained log exceeds capture limits", target.JobID)
		}
		if line.End > through {
			through = line.End
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	if retained < row.retainedBytes {
		return 0, fmt.Errorf("job %s retained output bytes are missing", target.JobID)
	}
	row.durableThrough, row.retainedBytes = max(row.durableThrough, through), retained
	row.reservedBytes, row.reservedChunks = max(row.reservedBytes, retained), max(row.reservedChunks, lines)
	return lines, nil
}

// unclosedReservations includes all retained non-live captures, terminal and
// archived too. Valid log evidence can only raise durable reservations.
func (s *Store) unclosedReservations(ctx context.Context, stats *seedStats) (int64, int64, error) {
	active, err := s.rec.RetainedOutputRecords(ctx)
	if err != nil {
		return 0, 0, err
	}
	stats.jobs = len(active)
	var bytes, chunks int64
	for _, record := range active {
		if s.liveCapture(record.JobTarget) != nil {
			continue
		}
		coverage := seam.JobOutputCoverage{JobTarget: record.JobTarget}
		if record.Output != nil {
			coverage = *record.Output
		}
		row := rowFromCoverage(coverage)
		if hasOutputReason(row.lossReasons, lossUnconfirmed) {
			// The reservation was charged before the uncertain append. Do not
			// inspect or repair that tail as a way to lower its retained quota.
			continue
		}
		lines, err := s.fromLog(ctx, record.JobTarget, &row)
		if err != nil {
			return 0, 0, fmt.Errorf("job %s output quota log: %w", record.JobID, err)
		}
		stats.logs, stats.lines = stats.logs+1, stats.lines+lines
		bytes += row.reservedBytes - coverage.ReservedBytes
		chunks += row.reservedChunks - coverage.ReservedChunks
	}
	return bytes, chunks, nil
}
