package recoverypolicy

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/continuationpolicy"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func ClassifyStop(ctx context.Context, e seam.RecoveryEvidence) *seam.TypedError {
	v := Classify(ctx, e)
	if v.Qualified {
		return nil
	}
	for _, action := range v.AvailableActions {
		if action == "stop_provider" {
			return nil
		}
	}
	failure := continuationpolicy.Failure(v.ReasonCode)
	failure.Message = v.Message
	return failure
}
