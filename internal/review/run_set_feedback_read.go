package review

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// readRunFeedbackResource returns a run review set's feedback resource while it
// is still queued for the proposal revision it answers. The resource is the
// book's own record and is used as written.
func readRunFeedbackResource(_ context.Context, _ seam.OpaqueID, resource FeedbackResource, command seam.ReviewCommand, _ seam.OpaqueID, proposal Proposal, state string) (FeedbackResource, error) {
	settled := resource.Delivery != (seam.ReviewFeedbackReceipt{})
	if state != "queued" || !((proposal.State == "proposed" && proposal.Revision == command.Revision && !settled) ||
		(proposal.State == "changes_requested" && proposal.Revision == command.Revision+1)) {
		return FeedbackResource{}, errors.New("review: run feedback resource is not queued for this proposal revision")
	}
	return resource, nil
}
