package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// retainForAdmission reserves the exact Jobs wrapper without ignoring the
// admission context while waiting for its lifetime lock.
func (u *deletionGuardUse) retainForAdmission(ctx context.Context, jobs *jobfiles.Store) error {
	return u.retainForOffer(ctx, jobs)
}

// BeginAdmissionDrain prevents new booked admissions and waits for the exact
// uses already retained by them. An unresolved admitted effect continues to
// hold its use until its owner proves settlement; shutdown cannot infer it.
// This scope does not establish cross-Store writer or effect authority.
func (s *Store) BeginAdmissionDrain() <-chan struct{} {
	return s.admissionUses.beginDrain()
}
