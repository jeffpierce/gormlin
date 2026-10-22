package conversation

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) AdmitChild(ctx context.Context, producer *WorkProducer, input seam.ChildCreateCommand) (seam.ChildAdmission, error) {
	return s.admitChild(ctx, producer, input, nil, nil)
}

// AdmitExecutableChild commits child admission and explicit runtime enrollment
// together. No failure may strand a newly admitted child outside the executor.
func (s *Store) AdmitExecutableChild(ctx context.Context, producer *WorkProducer, input seam.ChildCreateCommand, parentBinding seam.WorkBindingIntent) (seam.ChildAdmission, error) {
	return s.admitChild(ctx, producer, input, &parentBinding, nil)
}

// AdmitExecutableSelectionChild commits child admission and runtime enrollment
// together for either an accepted legacy binding or a route/model parent.
func (s *Store) AdmitExecutableSelectionChild(ctx context.Context, producer *WorkProducer, input seam.ChildCreateCommand, parentBinding *seam.WorkBindingIntent, parentRouteModel *seam.RouteModelCoordinate, hooks ...ChildAdmissionCommitHook) (seam.ChildAdmission, error) {
	if (parentBinding == nil) == (parentRouteModel == nil) {
		return seam.ChildAdmission{}, admissionProtocol("parent_selection", "Exactly one parent result selection is required.")
	}
	if len(hooks) > 1 {
		return seam.ChildAdmission{}, admissionProtocol("child_commit_hook_count", "Child admission accepts at most one host commit hook.")
	}
	return s.admitChild(ctx, producer, input, parentBinding, parentRouteModel, hooks...)
}
