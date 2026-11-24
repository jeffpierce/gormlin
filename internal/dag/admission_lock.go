package dag

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// These operations still share the background admission gate. Public Retry
// uses only run ownership, which every admission and admission recovery must
// hold from source qualification through its final write. Both acquisitions
// are nonblocking because callbacks can synchronously reenter the DAG.
func (s *Store) tryRunAdmission(ctx context.Context, runID seam.OpaqueID, backgroundGate bool) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if backgroundGate && !s.admit.TryLock() {
		return nil, admissionBusy("Another DAG admission is in progress. Retry after it settles.")
	}
	if _, busy := s.admittingRuns.LoadOrStore(runID, struct{}{}); busy {
		if backgroundGate {
			s.admit.Unlock()
		}
		return nil, admissionBusy("This DAG run has an admission in progress. Retry after it settles.")
	}
	return func() {
		s.admittingRuns.Delete(runID)
		if backgroundGate {
			s.admit.Unlock()
		}
	}, nil
}

func admissionBusy(message string) error {
	return seam.TypedError{Code: seam.CodeDAGHeld, Phase: seam.PhaseValidation, Retryability: seam.RetrySafeAfterBackoff,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationTransient,
		Message: message, UnderlyingCause: seam.UnderlyingCause{Source: "internal/dag", Type: "admission_busy"}}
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
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationTransient,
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
