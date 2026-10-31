package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadQualifiedWorkInvocationTx reads one exact invocation of a work origin
// with its original result and handoff.
func (s *Store) ReadQualifiedWorkInvocationTx(ctx context.Context, producer seam.WorkProducerIdentity, origin, operation seam.OpaqueID) (QualifiedWorkInvocation, error) {
	return readQualifiedWorkInvocation(ctx, origin, operation)
}

// ReadLatestQualifiedWorkInvocationTx reads the latest retained invocation of
// a work origin with its original result and handoff.
func (s *Store) ReadLatestQualifiedWorkInvocationTx(ctx context.Context, producer seam.WorkProducerIdentity, origin seam.OpaqueID) (QualifiedWorkInvocation, error) {
	return readLatestQualifiedWorkInvocation(ctx, origin)
}
