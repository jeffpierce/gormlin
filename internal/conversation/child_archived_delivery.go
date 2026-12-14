package conversation

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ArchivedChildPrincipal reads only the identity retained by the original admission.
func ArchivedChildPrincipal(job jobfiles.Job) (seam.OpaqueID, error) {
	var rec childOriginRecord
	if job.Kind != childJobKind || json.Unmarshal(job.Body, &rec) != nil || rec.Admission.Producer.PrincipalID == "" {
		return "", fmt.Errorf("child principal is unavailable")
	}
	return rec.Admission.Producer.PrincipalID, nil
}

// AuthorizeArchivedChildReview never substitutes a current principal for the
// one retained at the original child admission.
func (s *Store) AuthorizeArchivedChildReview(_ context.Context, job jobfiles.Job, principal seam.OpaqueID) error {
	var rec childOriginRecord
	if principal == "" || job.Kind != childJobKind || json.Unmarshal(job.Body, &rec) != nil ||
		rec.Admission.Producer.PrincipalID == "" || rec.Admission.Producer.PrincipalID != principal {
		return seam.TypedError{Code: seam.CodeJobMissing, Message: "The archived child could not be verified for this operator."}
	}
	return nil
}

// ArchivedJobDeliveryReview reads the retained assignment directly: archived
// child state is not part of the live roster. A child settled at a start owes
// its parent nothing (its results stay available on it), and a publication
// receipt is read as the delivery it records.
func (s *Store) ArchivedJobDeliveryReview(ctx context.Context, job jobfiles.Job) (string, error) {
	var rec childOriginRecord
	if job.Kind != childJobKind {
		return "", fmt.Errorf("job %s is not a child assignment", job.ID)
	}
	if err := json.Unmarshal(job.Body, &rec); err != nil {
		return "", fmt.Errorf("read retained child assignment %s: %w", job.ID, err)
	}
	if rec.RestartSettled != nil {
		return "", nil
	}
	rec.collapseResultRows()
	results := make(map[seam.OpaqueID]seam.ChildResultObservation, len(rec.Results))
	for _, obs := range rec.Results {
		if obs.ResultID != "" {
			results[obs.ResultID] = obs
		}
	}
	publications := make(map[seam.OpaqueID]seam.ChildResultPublication, len(rec.Publications)+len(rec.PublicationProgress))
	for _, pub := range rec.Publications {
		if pub.ResultID != "" {
			publications[pub.ResultID] = pub
		}
	}
	// A result's last progress row is its state: a prepared row that a later row
	// for the same result moved on is not awaiting delivery.
	lastPhase := make(map[seam.OpaqueID]string, len(rec.PublicationProgress))
	for _, p := range rec.PublicationProgress {
		if p.Publication.ResultID == "" {
			continue
		}
		publications[p.Publication.ResultID] = p.Publication
		lastPhase[p.Publication.ResultID] = p.Phase
	}
	pending := false
	for _, phase := range lastPhase {
		pending = pending || phase == "prepared"
	}
	if err := ctx.Err(); err != nil {
		return "Child result delivery could not be checked. Inspect the parent conversation before sending it again.", nil
	}
	quiet := make(map[seam.OpaqueID]bool, len(rec.Quiet))
	for _, q := range rec.Quiet {
		quiet[q.ResultID] = true
	}
	for id, obs := range results {
		if obs.Source.Kind == childSourceNativeAbandon || obs.Source.Kind == childSourceOrdinaryAbandon || quiet[id] {
			continue
		}
		if _, hasPublication := publications[id]; !hasPublication {
			return "Child result delivery could not be checked. Inspect the parent conversation before sending it again.", nil
		}
	}
	if pending {
		return "A retained child result is awaiting delivery. Inspect the parent conversation before taking further action.", nil
	}
	return "", nil
}
