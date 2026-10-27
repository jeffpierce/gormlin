package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// joinWorkInvocationRegistered: whether an operation is a registered work
// invocation (first or continuation) of any origin.
func joinWorkInvocationRegistered(_ context.Context, _ seam.OpaqueID) (bool, error) {
	return false, joinNeeds("whether an operation is a registered work invocation")
}

// joinConversationResultAnchor: the accepted invocation of this origin that
// precedes a later accepted operation in the same conversation, with the
// conversation sequence of both accepted frames.
func joinConversationResultAnchor(_ context.Context, _ seam.OpaqueID, _ seam.Accepted) (anchor seam.OpaqueID, anchorSequence, laterSequence int64, found bool, err error) {
	return "", 0, 0, false, joinNeeds("the accepted invocation that anchors a supplemental child result")
}
