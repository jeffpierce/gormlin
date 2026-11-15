package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Legacy publication receipts have no activation progress. Keep their review
// visible on the child without replacing an existing execution failure.
func (s *Store) annotateLegacyChildDelivery(ctx context.Context, row *seam.WorkerRosterRow) {
	st, err := s.children()
	if err != nil {
		return
	}
	type candidate struct {
		obs seam.ChildResultObservation
		pub seam.ChildResultPublication
	}
	var candidates []candidate
	st.mu.Lock()
	for id, pub := range st.published {
		if _, modern := st.progress[id]; modern {
			continue
		}
		obs, found := st.results[id]
		if (found && obs.ChildWorkOriginID == row.WorkOriginID) || (pub.Wake.ParentWorkOriginID != nil && *pub.Wake.ParentWorkOriginID == row.WorkOriginID) {
			candidates = append(candidates, candidate{obs, pub})
		}
	}
	st.mu.Unlock()
	for _, c := range candidates {
		confirmed, err := s.legacyChildPublicationDelivered(ctx, c.obs, c.pub)
		if err == nil && confirmed {
			continue
		}
		const message = "A previous child result delivery is unconfirmed. Inspect the parent conversation before sending it again."
		if row.Error == nil {
			row.Error = &seam.TypedError{Code: seam.CodeUnsafeRetry, Phase: seam.PhaseRouting, Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever, Resumption: seam.ResumptionReconcileBeforeRetry, Presentation: seam.PresentationUserAction, Message: message,
				UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation", Type: "child_publication_delivery_unknown"}}
		} else {
			copy := *row.Error
			copy.Message += " " + message
			row.Error = &copy
		}
		return
	}
}
