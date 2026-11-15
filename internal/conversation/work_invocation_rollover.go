package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// OperationHasRollover reports whether a context rollover was started from
// this operation. Committed rollovers are rebuilt from the successor's
// transcript fact at boot; one that had not committed ends with the process.
func (s *Store) OperationHasRollover(ctx context.Context, operation seam.OpaqueID) (bool, error) {
	_, found, err := joinRolloverCommandBySource(ctx, operation)
	return found, err
}
