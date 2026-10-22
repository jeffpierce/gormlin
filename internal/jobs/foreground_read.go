package jobs

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadForeground returns the exact waiter and terminal-result delivery for a
// foreground target. A legacy/background target deliberately returns nil,nil.
func (s *Store) ReadForeground(ctx context.Context, target seam.JobTarget) (*seam.JobWaiter, *seam.JobResultOutboxRecord, error) {
	if err := validateTarget(target); err != nil {
		return nil, nil, err
	}
	tx, err := s.read(ctx)
	if err != nil {
		return nil, nil, safeDBError("begin foreground status read", err)
	}
	defer tx.Close()
	if _, err = loadJob(ctx, tx, target); err != nil {
		return nil, nil, err
	}
	waiter, err := loadWaiterForJob(ctx, tx, target, "")
	if err != nil {
		var missing *Error
		if errors.As(err, &missing) && missing.Code == seam.CodeJobMissing {
			return nil, nil, nil
		}
		return nil, nil, err
	}
	delivery, err := readOutboxByWaiter(ctx, tx, waiter)
	if err != nil {
		return nil, nil, err
	}
	return &waiter, delivery, nil
}
