package conversation

import "github.com/jeffpierce/gormlin/internal/seam"

// OperationHasRollover reports whether a context rollover was started from
// this operation. Committed rollovers are rebuilt from the successor's
// transcript fact at boot; one that had not committed ends with the process.
func (s *Store) OperationHasRollover(operation seam.OpaqueID) bool {
	_, found := rolloverFromSource(operation)
	return found
}
