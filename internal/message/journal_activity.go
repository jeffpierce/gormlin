package message

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// IsOperationActive answers from the host-owned operation registry, not from
// a recent-terminal cache or a database reservation. An operation enters
// this registry before the journal admission call and leaves only at terminal
// finalization, so the admission-to-registration boundary is covered.
func (a *Authority) IsOperationActive(ctx context.Context, operationID seam.OpaqueID) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closing {
		return false, errors.New("message authority is closing")
	}
	op := a.inFlight[operationID]
	return op != nil && !op.terminal, nil
}
