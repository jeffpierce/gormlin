package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// admissionReached is how far one admission got before it returned. A step
// that fails after its reservation was saved, or after a child was enrolled,
// has a committed effect: the reserved attempt (and any child) stays on the
// run for recovery, so its event must not say no effect.
type admissionReached int

const (
	admissionNothing admissionReached = iota
	admissionReserved
	admissionChildEnrolled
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

// noteAdmittedChild records an enrolled child once it has an identity, even
// when the admission then returned an error.
func noteAdmittedChild(ctx context.Context, workOriginID seam.OpaqueID) {
	if workOriginID != "" {
		noteAdmission(ctx, admissionChildEnrolled)
	}
}

func (r admissionReached) String() string {
	switch r {
	case admissionReserved:
		return "reserved"
	case admissionChildEnrolled:
		return "child_enrolled"
	}
	return "nothing"
}
