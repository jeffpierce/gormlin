package message

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// IsUsageAttemptActive qualifies an interval against this host's exact current
// adapter invocation. Cancellation intent does not falsely end that invocation.
func (a *Authority) IsUsageAttemptActive(ctx context.Context, operationID, attemptID seam.OpaqueID) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if operationID == "" || attemptID == "" {
		return false, nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	op := a.inFlight[operationID]
	return op != nil && !op.terminal && op.attemptID == attemptID, nil
}

var _ seam.UsageAttemptActivity = (*Authority)(nil)
