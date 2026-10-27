package dag

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// readDAGInvocation reads the qualified invocation of one origin of this
// package's producer. A missing invocation is (zero, false, nil).
func readDAGInvocation(ctx context.Context, store *conversation.Store, identity seam.WorkProducerIdentity, origin seam.OpaqueID, operation seam.OpaqueID) (conversation.QualifiedWorkInvocation, bool, error) {
	if identity.Kind != producerKind {
		return conversation.QualifiedWorkInvocation{}, false, invalid("invocation_producer", "The work origin is not a Jobs producer.")
	}
	var out conversation.QualifiedWorkInvocation
	var err error
	if operation == "" {
		out, err = store.ReadLatestQualifiedWorkInvocationTx(ctx, nil, identity, origin)
	} else {
		out, err = store.ReadQualifiedWorkInvocationTx(ctx, nil, identity, origin, operation)
	}
	var typedErr seam.TypedError
	if errors.As(err, &typedErr) && typedErr.UnderlyingCause.Type == "work_invocation_missing" {
		return conversation.QualifiedWorkInvocation{}, false, nil
	}
	return out, err == nil, err
}
