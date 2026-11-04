package joboutput

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// fromLog raises row's retained, durable and reserved totals to what
// jobs/<job_id>.log actually holds. The log is the authority for a capture
// that never closed, because the job file's totals are written only on first
// loss, at finish and at abandon. It returns the number of lines read.
func (s *Store) fromLog(target seam.JobTarget, row *captureRow) (int64, error) {
	var lines, retained, through int64
	err := s.files.ReadJSONL(logPath(target), func(raw []byte) error {
		var line logLine
		if err := decodeLine(raw, &line); err != nil {
			return err
		}
		lines++
		retained += line.End - line.Start
		if line.End > through {
			through = line.End
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	row.durableThrough, row.retainedBytes = max(row.durableThrough, through), retained
	row.reservedBytes, row.reservedChunks = max(row.reservedBytes, retained), max(row.reservedChunks, lines)
	return lines, nil
}

// unclosedReservations is what the unclosed, non-live captures of active jobs
// hold in their logs beyond what their job files recorded.
func (s *Store) unclosedReservations(ctx context.Context) (int64, int64, error) {
	active, err := s.jobs.Active(ctx)
	if err != nil {
		return 0, 0, err
	}
	var bytes, chunks int64
	for _, record := range active {
		if record.Output == nil || record.Output.Closed || s.liveCapture(record.JobTarget) != nil {
			continue
		}
		row := rowFromCoverage(*record.Output)
		if _, err := s.fromLog(record.JobTarget, &row); err != nil {
			s.log.Warn("job output log unreadable while seeding the quota", "job_id", record.JobID, "cause", err.Error(), "effect", "job output not counted against the quota")
			continue
		}
		bytes += row.reservedBytes - record.Output.ReservedBytes
		chunks += row.reservedChunks - record.Output.ReservedChunks
	}
	return bytes, chunks, nil
}
