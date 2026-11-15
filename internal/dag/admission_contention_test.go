package dag

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestAdmissionContentionPreservesWrappedCauses(t *testing.T) {
	owner := seam.TypedError{Code: seam.CodeDAGHeld, UnderlyingCause: seam.UnderlyingCause{Source: "internal/dag", Type: "run_owner_busy"}}
	for _, err := range []error{
		fmt.Errorf("pin: %w", jobfiles.ErrFinalizationBusy),
		errors.Join(held("other", "other"), owner),
		jobfiles.ErrBaselineWatchCapacity, jobfiles.ErrFinalizationChanged,
		jobfiles.ErrWriteUnconfirmed, context.Canceled,
	} {
		if !admissionNeedsReconciliation(err) {
			t.Fatalf("conflict was treated as refusal: %v", err)
		}
	}
	if admissionNeedsReconciliation(held("invalid_route", "route unavailable")) {
		t.Fatal("ordinary refusal classified as contention")
	}
}
