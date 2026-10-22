package message

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) recordUnavailableModel(ctx context.Context, operationID seam.OpaqueID,
	coordinate *seam.RouteModelCoordinate, outcome seam.DispatchOutcome) seam.DispatchOutcome {
	if outcome.Failure == nil || outcome.Failure.UnderlyingCause.Source != "provider.gemini" ||
		outcome.Failure.UnderlyingCause.Type != "model_retired" ||
		outcome.Failure.UnderlyingCause.ProviderStatus != "404" {
		return outcome
	}
	if coordinate != nil && a.recordModelUnavailable != nil &&
		a.recordModelUnavailable(ctx, operationID, *coordinate, 404, "model_retired") == nil {
		return outcome
	}
	failure := *outcome.Failure
	failure.Message += " Gormlin could not save this model's unavailable mark, so it may still appear selectable after a refresh."
	outcome.Failure = &failure
	return outcome
}

func (a *Authority) recordAcceptedModel(ctx context.Context, operationID seam.OpaqueID,
	coordinate *seam.RouteModelCoordinate, outcome seam.DispatchOutcome) {
	if coordinate == nil || outcome.Failure != nil || outcome.TerminalEventType != seam.StreamMessageCompleted ||
		a.recordModelAccepted == nil {
		return
	}
	_ = a.recordModelAccepted(ctx, operationID, *coordinate)
}
