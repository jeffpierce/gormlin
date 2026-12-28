package review

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// readRunFeedbackResource returns a run review set's feedback resource while it
// is still queued. The resource is the book's own record and is used as written.
func readRunFeedbackResource(resource FeedbackResource, proposal Proposal, state string) (FeedbackResource, error) {
	settled := resource.Delivery != (seam.ReviewFeedbackReceipt{})
	if state != "queued" || (proposal.State != "changes_requested" && (proposal.State != "proposed" || settled)) {
		return FeedbackResource{}, errors.New("review: this feedback is no longer queued")
	}
	return resource, nil
}
