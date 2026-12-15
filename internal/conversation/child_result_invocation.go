package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The invocation book is keyed by origin. Select the requested operation
// directly, including a later turn running in a successor chat.
func readChildSourceInvocation(ctx context.Context, evidence childOriginEvidence, source seam.ChildResultSource) (workInvocationStored, error) {
	return readExactWorkInvocation(ctx, evidence.Receipt.WorkOriginID, source.OperationID)
}
