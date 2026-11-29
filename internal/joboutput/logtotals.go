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

type logReader func(context.Context, seam.JobTarget, bool, func([]byte) error) error

func (s *Store) totalsFromLog(ctx context.Context, target seam.JobTarget, row *captureRow, read logReader) (int64, error) {
	if row.target != target || row.reservedBytes < 0 || row.reservedChunks < 0 || row.retainedBytes < 0 || row.droppedBytes < 0 || row.durableThrough < 0 || row.reservedBytes > seam.JobOutputPerJobBytes {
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
		if retained > seam.JobOutputPerJobBytes {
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
