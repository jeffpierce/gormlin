package conversation

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Each function here names state owned by code outside the conv-transcript
// leaf that must be reachable in process. They fail at the cause until the
// join provides the owner's real answer.

// recordAttachmentAcknowledgement: attachments.go must keep an attachment's
// acknowledged sequence in process.
func recordAttachmentAcknowledgement(_ context.Context, coord seam.AttachmentCoordinate, through int64) error {
	return errors.New("join need: attachments.go must record acknowledged sequence for attachment " + string(coord.AttachmentID))
}

// retainedAnswerAttached: attachments.go must say whether the endpoint holds
// an open attachment to the conversation.
func retainedAnswerAttached(_ context.Context, _ seam.SurfaceEndpoint, conversationID string) (bool, error) {
	return false, errors.New("join need: attachments.go must report the open attachment for conversation " + conversationID)
}

// conversationPrincipalID: the single principal of this installation.
func conversationPrincipalID(_ context.Context) (seam.OpaqueID, error) {
	return "", errors.New("join need: the catalog owner must provide the conversation principal id")
}

// readWorkOriginProducer: work-origin owner provides the producer identity and
// origin kind of a work origin id.
func readWorkOriginProducer(_ context.Context, originID seam.OpaqueID) (seam.WorkProducerIdentity, string, error) {
	return seam.WorkProducerIdentity{}, "", errors.New("join need: work-origin owner must provide producer identity for origin " + string(originID))
}

// newestCheckpointGeneration: context-checkpoint owner provides the newest
// covered generation at or before through for a conversation.
func newestCheckpointGeneration(_ context.Context, _ seam.OpaqueID, _ int) (int, error) {
	return 0, nil
}

// savedBranchChoice: model-choice owner provides the saved route choice of a
// conversation, nil when none.
func savedBranchChoice(_ context.Context, conversationID seam.OpaqueID) (*seam.RouteModelIntent, error) {
	return nil, errors.New("join need: model-choice owner must provide the saved choice of conversation " + string(conversationID))
}
