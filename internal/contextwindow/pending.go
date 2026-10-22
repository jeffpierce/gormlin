package contextwindow

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A new admission does not erase an earlier provider observation. Keep its
// exact source coordinates visible until this request supplies usable usage.
func retainPendingMeasurement(ctx context.Context, reader seam.UsageContextReader, inventory Inventory,
	target Target, latest *seam.UsageAttemptView) seam.ContextWindowMeasurement {
	unknown := Unknown(target.ConversationID, "request_in_progress")
	history, ok := reader.(seam.UsagePriorContextReader)
	if !ok {
		return unknown
	}
	cursor := latest.Attribution
	for ctx.Err() == nil {
		previous, err := history.PreviousCompletedContextAttempt(ctx, cursor)
		if err != nil {
			unknown.Reason = "prior_context_read_failed"
			return unknown
		}
		if previous == nil {
			return unknown
		}
		prior := previous.Attribution
		// Defend against a malformed optional reader returning another chat or
		// looping on the same/newer admission. Model/account checks also remain
		// inside measureAttempt; a prior observation never changes the target.
		if prior.ConversationID != cursor.ConversationID || prior.AttemptID == "" ||
			prior.AttemptID == cursor.AttemptID || prior.AdmittedAt.After(cursor.AdmittedAt) ||
			(prior.AdmittedAt.Equal(cursor.AdmittedAt) && prior.AttemptID >= cursor.AttemptID) || previous.FinishedAt == nil {
			unknown.Reason = "prior_context_scope_mismatch"
			return unknown
		}
		measurement := measureAttempt(ctx, reader, inventory, target, previous)
		if measurement.Status == "observed" {
			measurement.NewerAttemptID = latest.Attribution.AttemptID
			admitted := latest.Attribution.AdmittedAt
			measurement.NewerAdmittedAt = &admitted
			return measurement
		}
		cursor = prior
	}
	return unknown
}
