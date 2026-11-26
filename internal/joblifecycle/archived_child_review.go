package joblifecycle

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type archivedChildAuthorizer interface {
	AuthorizeArchivedChildReview(context.Context, jobfiles.Job, seam.OpaqueID) error
}

// ReadArchivedChildReview is a read of one exact retained child, independent
// of the capped archive list. The caller supplies host-stamped principal.
func (s *Service) ReadArchivedChildReview(ctx context.Context, principal seam.OpaqueID, id string) (seam.ArchivedChildReviewReply, error) {
	var out seam.ArchivedChildReviewReply
	missing := seam.TypedError{Code: seam.CodeJobMissing, Message: "This archived child is unavailable."}
	if s == nil || s.jobs == nil || principal == "" || id == "" {
		return out, missing
	}
	finish, err := s.jobs.BeginOwnerOperation(ctx, id)
	if err != nil {
		return out, missing
	}
	defer finish()
	job, placement, err := s.jobs.ReadArchived(ctx, id)
	if err != nil || job.Kind != "child" {
		return out, missing
	}
	s.mu.Lock()
	use, useErr := s.enterOwnedKindLocked(job.Kind, job.ID, "review")
	owner := s.syncers[job.Kind]
	s.mu.Unlock()
	if useErr != nil {
		return out, missing
	}
	if use != nil {
		defer use.completeUse(job.ID, "review", false)
	}
	authorizer, ok := owner.(archivedChildAuthorizer)
	if !ok || authorizer.AuthorizeArchivedChildReview(ctx, job, principal) != nil {
		return out, missing
	}
	reviewer, ok := owner.(ArchivedDeliveryReviewer)
	if !ok {
		return out, missing
	}
	readCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	review, reviewErr := reviewer.ArchivedJobDeliveryReview(readCtx, job)
	row := seam.ArchivedJob{ID: job.ID, Kind: job.Kind, Title: job.Title, State: job.State, Cause: job.Cause, CreatedAt: job.CreatedAt, UpdatedAt: job.UpdatedAt, Month: placement.Month}
	if at := placement.ArchivedAt; !at.IsZero() {
		row.ArchivedAt = &at
	}
	if reviewErr != nil {
		row.DeliveryReview = "Child result delivery could not be verified. Inspect the parent conversation before sending it again."
	} else {
		row.DeliveryReview, row.OwnerConversationID = review, job.Owner.ConversationID
	}
	out.Job = row
	return out, nil
}
