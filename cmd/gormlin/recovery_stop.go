package main

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/recoverypolicy"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (hostClassifier) ClassifyRecoveryStop(ctx context.Context, e seam.RecoveryEvidence) *seam.TypedError {
	return recoverypolicy.ClassifyStop(ctx, e)
}
