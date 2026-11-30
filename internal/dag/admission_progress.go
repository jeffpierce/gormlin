package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// admissionReached is how far one admission got before it returned, each
// stage confirmed by the call that reached it. A step that fails after its
// reservation was saved has a committed effect: the reserved attempt (and any
// child) stays on the run for recovery, so its event must not say no effect.
// An assigned child ID is not enrollment: owner retention, workspace, activation
// or publication can still fail after it.
type admissionReached int

const (
	admissionNothing       admissionReached = iota
	admissionReserved                       // the reservation's run write returned nil
	admissionChildAssigned                  // the child has a work origin ID, nothing more
	admissionChildRetained                  // the owner saved that exact child on the run
	admissionChildEnrolled                  // the child admission returned nil: activated and published
)

type admissionProgressKey struct{}

// withAdmissionProgress gives ctx a tracker that admitTaskLocked advances.
func withAdmissionProgress(ctx context.Context) (context.Context, *admissionReached) {
	p := new(admissionReached)
	return context.WithValue(ctx, admissionProgressKey{}, p), p
}

// noteAdmission records that the admission on ctx reached stage. It is a
// no-op without a tracker.
func noteAdmission(ctx context.Context, stage admissionReached) {
	if p, _ := ctx.Value(admissionProgressKey{}).(*admissionReached); p != nil && stage > *p {
		*p = stage
	}
}

// noteAdmittedChild records what the child admission confirmed when it
// returned: enrollment only when it returned nil, otherwise just that an
// identity was assigned.
func noteAdmittedChild(ctx context.Context, workOriginID seam.OpaqueID, err error) {
	switch {
	case err == nil:
		noteAdmission(ctx, admissionChildEnrolled)
	case workOriginID != "":
		noteAdmission(ctx, admissionChildAssigned)
	}
}

// retainNoted is the owner's Retain: it saves the exact child on the run and
// notes that only once the save returned nil.
func (s *Store) retainNoted(ctx context.Context, runID, taskID, attemptID seam.OpaqueID, child seam.ChildAdmission) error {
	if child.WorkOriginID != "" {
		noteAdmission(ctx, admissionChildAssigned)
	}
	if err := s.retainAdmittedChild(ctx, runID, taskID, attemptID, child); err != nil {
		return err
	}
	noteAdmission(ctx, admissionChildRetained)
	return nil
}

func (r admissionReached) String() string {
	switch r {
	case admissionReserved:
		return "reserved"
	case admissionChildAssigned:
		return "child_assigned"
	case admissionChildRetained:
		return "child_retained"
	case admissionChildEnrolled:
		return "child_enrolled"
	}
	return "nothing"
}
