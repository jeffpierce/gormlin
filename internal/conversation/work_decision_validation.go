package conversation

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

// validateDecisionObservation is kept for its out-of-slice callers; the saved
// decision is the operator's own record and is not re-checked.
func validateDecisionObservation(_ seam.WorkDispatchCommand, _ seam.OpaqueID, _ seam.Accepted, _ seam.Outcome) error {
	return nil
}
