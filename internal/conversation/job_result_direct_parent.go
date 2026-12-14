package conversation

import "github.com/jeffpierce/gormlin/internal/seam"

// HasActiveDispatch tells the DAG progress pass whether the named worker
// can still make progress in this process.
func (s *Store) HasActiveDispatch(operation seam.OpaqueID) bool {
	intent, found := dispatchIntentFor(string(operation))
	return found && intent.Active
}
