package pricing

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

func refreshRecalculationKey(estimateID, snapshotID seam.OpaqueID) string {
	return "refresh-recalc:" + string(estimateID) + ":" + string(snapshotID)
}

// recalculationFor finds the one linked correction of estimateID against
// snapshotID that an ordinary refresh already made.
func (s *Store) recalculationFor(estimateID, snapshotID seam.OpaqueID) (seam.PricingEstimate, bool) {
	rec, ok := s.mem.estimate(estimateID)
	if !ok {
		return seam.PricingEstimate{}, false
	}
	key := refreshRecalculationKey(estimateID, snapshotID)
	var best *estimateRecord
	for _, candidate := range s.mem.forAttempt(rec.result.AttemptID) {
		if candidate.original == estimateID && candidate.result.SnapshotID == snapshotID && candidate.key == key {
			c := candidate
			if best == nil || !c.result.CalculatedAt.Before(best.result.CalculatedAt) {
				best = &c
			}
		}
	}
	if best == nil {
		return seam.PricingEstimate{}, false
	}
	return best.result, true
}
