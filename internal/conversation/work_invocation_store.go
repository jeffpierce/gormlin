package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadQualifiedWorkInvocation reads one exact invocation of a work origin
// with its original result and handoff.
func (s *Store) ReadQualifiedWorkInvocation(ctx context.Context, producer seam.WorkProducerIdentity, origin, operation seam.OpaqueID) (QualifiedWorkInvocation, error) {
	return readQualifiedWorkInvocation(ctx, origin, operation)
}

// ReadLatestQualifiedWorkInvocation reads the latest retained invocation of
// a work origin with its original result and handoff.
func (s *Store) ReadLatestQualifiedWorkInvocation(ctx context.Context, producer seam.WorkProducerIdentity, origin seam.OpaqueID) (QualifiedWorkInvocation, error) {
	return readLatestQualifiedWorkInvocation(ctx, origin)
}
