package dag

import "github.com/jeffpierce/gormlin/internal/seam"

// activeHold qualifies the current attempt's open or settling worker hold.
func activeHold(r *runDoc, attempt seam.OpaqueID) bool {
	for _, h := range r.Holds {
		if h.AttemptID == attempt && (h.State == holdOpen || h.State == holdRuled || h.State == holdCancel) {
			return true
		}
	}
	return false
}
