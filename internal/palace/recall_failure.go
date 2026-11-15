package palace

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *RecallService) recallPageFailure(op, database string, started time.Time, err error) (seam.PalaceRecallPage, error) {
	cause := "recall_page_failed"
	if errors.Is(err, context.Canceled) {
		cause = "cancelled"
	} else if errors.Is(err, context.DeadlineExceeded) {
		cause = "deadline_exceeded"
	}
	s.doneLog(op, database, started, 0, "", "", "failed", cause)
	return seam.PalaceRecallPage{}, err
}
