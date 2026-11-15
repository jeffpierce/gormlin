package goals

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// qualifyPriorAttribution preserves memberships and prior receipts. A later
// independently justified link can be deduplicated without a durable source
// record, so even a disproved repair cannot prove that its membership is
// unsupported. Mark it unallocated and record exact supersession when proven.
func qualifyPriorAttribution(g *goal, verified seam.GoalUsageAttributionRepair) bool {
	changed := false
	for _, old := range append([]seam.GoalUsageAttributionRepair(nil), g.body.Repairs...) {
		if old.Disposition != "attributed" || old.Candidate.WorkOriginID != verified.Candidate.WorkOriginID || old.AttemptID == "" || old.Source.OperationID == verified.Source.OperationID {
			continue
		}
		claims := 0
		for _, item := range g.body.Repairs {
			if item.Disposition == "attributed" && item.AttemptID == old.AttemptID {
				claims++
			}
		}
		exact := claims == 1
		for _, m := range g.body.Memberships {
			if m.AttemptID == old.AttemptID && (m.GoalRevision != old.Candidate.GoalRevision || m.WorkRole != "delegated" || !m.LinkedAt.Equal(old.ObservedAt)) {
				exact = false
			}
		}
		if exact {
			correction := seam.GoalUsageAttributionRepair{Candidate: verified.Candidate, Source: verified.Source, AttemptID: old.AttemptID,
				Disposition: "superseded", Cause: "previous recovery selected a different child operation", ObservedAt: verified.ObservedAt}
			if !hasRepairObservation(g, correction) {
				g.body.Repairs = append(g.body.Repairs, correction)
				changed = true
			}
		}
		if markAttributionUnallocated(g, old.AttemptID, "previous recovery selected a different child operation; independent attribution is unproven", verified.ObservedAt) {
			changed = true
		}
	}
	return changed
}

func qualifyUnprovenAttribution(g *goal, observation seam.GoalUsageAttributionRepair) bool {
	changed := false
	for _, old := range g.body.Repairs {
		if old.Disposition == "attributed" && old.Candidate.WorkOriginID == observation.Candidate.WorkOriginID && old.AttemptID != "" {
			changed = markAttributionUnallocated(g, old.AttemptID, "prior child attribution cannot be requalified", observation.ObservedAt) || changed
		}
	}
	return changed
}

func markAttributionUnallocated(g *goal, attempt seam.OpaqueID, reason string, at time.Time) bool {
	for _, item := range g.body.Unallocated {
		if item.AttemptID == attempt {
			return false
		}
	}
	g.body.Unallocated = append(g.body.Unallocated, unallocatedRecord{AttemptID: attempt, Reason: reason, ObservedAt: at})
	return true
}
