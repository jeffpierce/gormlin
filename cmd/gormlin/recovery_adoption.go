package main

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/recoverypolicy"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (hostClassifier) ClassifyAdoption(ctx context.Context, e seam.RecoveryAdoptionEvidence) *seam.TypedError {
	return recoverypolicy.ClassifyAdoption(ctx, e)
}
