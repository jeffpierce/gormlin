package review

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// OpenFeedbackProducer is the trusted executor factory, never a bridge action.
func (h *Host) OpenFeedbackProducer(ctx, lifetime context.Context, resourceID seam.OpaqueID) (*conversation.WorkProducer, seam.WorkProducerIdentity, error) {
	if h == nil || h.feedback == nil {
		return nil, seam.WorkProducerIdentity{}, errors.New("review: feedback execution authority is unavailable")
	}
	return h.feedback.OpenProducer(ctx, lifetime, resourceID)
}
