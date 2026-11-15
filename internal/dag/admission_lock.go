package dag

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Admission can call out to owners which synchronously reenter the DAG. A
// nonblocking acquisition makes that reentry a no-effect retry, even when the
// nested call names a different run in this Store.
func tryTaskAdmission(ctx context.Context, lock *sync.Mutex) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if lock.TryLock() {
		return nil
	}
	return seam.TypedError{Code: seam.CodeDAGHeld, Phase: seam.PhaseValidation, Retryability: seam.RetrySafeAfterBackoff,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionReconcileBeforeRetry, Presentation: seam.PresentationTransient,
		Message: "Another DAG admission is in progress. Retry after it settles.", UnderlyingCause: seam.UnderlyingCause{Source: "internal/dag", Type: "admission_busy"}}
}

func taskAdmissionBusy(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.UnderlyingCause.Source == "internal/dag" && typed.UnderlyingCause.Type == "admission_busy"
}

func tryWorktreeOffer(ctx context.Context, lock *sync.Mutex) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if lock.TryLock() {
		return nil
	}
	return seam.TypedError{Code: seam.CodeDAGHeld, Phase: seam.PhaseValidation, Retryability: seam.RetrySafeAfterBackoff,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionReconcileBeforeRetry, Presentation: seam.PresentationTransient,
		Message: "Another worktree offer is in progress. Retry after it settles.", UnderlyingCause: seam.UnderlyingCause{Source: "internal/dag", Type: "worktree_offer_busy"}}
}

// Waiting for admission ownership must honor the executor's bounded context.
// Stop uses only the final activation fence, never this provisioning boundary.
func lockAdmission(ctx context.Context, lock *sync.Mutex) error {
	timer := time.NewTicker(10 * time.Millisecond)
	defer timer.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if lock.TryLock() {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}
}
