package main

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/continuationpolicy"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The host owns policy; its shared implementation is also exercised by resource witnesses.
func (hostClassifier) DecideContinuation(ctx context.Context, ev seam.ContinuationEvidence) (seam.ContinuationDecision, *seam.TypedError) {
	return continuationpolicy.Decide(ctx, ev)
}
func continuationError(reason string) *seam.TypedError { return continuationpolicy.Failure(reason) }
