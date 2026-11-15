package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ArchivedChildPrincipal reads only the identity retained by the original admission.
func ArchivedChildPrincipal(job jobfiles.Job) (seam.OpaqueID, error) {
	var rec childOriginRecord
	if job.Kind != childJobKind || json.Unmarshal(job.Body, &rec) != nil || rec.Admission.WorkOriginID == "" || string(rec.Admission.WorkOriginID) != job.ID || rec.Admission.Producer.PrincipalID == "" {
		return "", fmt.Errorf("child principal is unavailable")
	}
	adm := rec.Admission
	if (adm.Source.ConversationID != "" && adm.Producer.ConversationID != "" && adm.Source.ConversationID != adm.Producer.ConversationID) ||
		(adm.Source.StandingAgentID != "" && adm.Producer.StandingAgentID != "" && adm.Source.StandingAgentID != adm.Producer.StandingAgentID) ||
		(job.Owner.ConversationID != "" && adm.Source.ConversationID != "" && job.Owner.ConversationID != string(adm.Source.ConversationID)) ||
		(job.Owner.StandingAgentID != "" && adm.Child.StandingAgentID != "" && job.Owner.StandingAgentID != string(adm.Child.StandingAgentID)) {
		return "", fmt.Errorf("child owner is inconsistent")
	}
	return rec.Admission.Producer.PrincipalID, nil
}

// AuthorizeArchivedChildReview never substitutes a current principal for the
// one retained at the original child admission.
func (s *Store) AuthorizeArchivedChildReview(_ context.Context, job jobfiles.Job, principal seam.OpaqueID) error {
	var rec childOriginRecord
	if principal == "" || job.Kind != childJobKind || json.Unmarshal(job.Body, &rec) != nil ||
		rec.Admission.WorkOriginID == "" || string(rec.Admission.WorkOriginID) != job.ID ||
		rec.Admission.Producer.PrincipalID == "" || rec.Admission.Producer.PrincipalID != principal {
		return seam.TypedError{Code: seam.CodeJobMissing, Message: "The archived child could not be verified for this operator."}
	}
	return nil
}

// ArchivedJobDeliveryReview reads the retained assignment directly: archived
// child state is not part of the live roster or restart candidate book.
func (s *Store) ArchivedJobDeliveryReview(ctx context.Context, job jobfiles.Job) (string, error) {
	var rec childOriginRecord
	if job.Kind != childJobKind || json.Unmarshal(job.Body, &rec) != nil || rec.Admission.WorkOriginID == "" || string(rec.Admission.WorkOriginID) != job.ID ||
		rec.Admission.Source.ConversationID == "" || string(rec.Admission.Source.ConversationID) != job.Owner.ConversationID || rec.Admission.Source.ConversationID != rec.Admission.Producer.ConversationID || rec.Admission.Source.StandingAgentID != rec.Admission.Producer.StandingAgentID {
		return "", fmt.Errorf("retained child assignment identity is unavailable")
	}
	results := make(map[seam.OpaqueID]seam.ChildResultObservation, len(rec.Results))
	for _, obs := range rec.Results {
		if obs.ResultID == "" || obs.ChildWorkOriginID != rec.Admission.WorkOriginID || obs.Producer != rec.Admission.Producer || obs.Parent.ConversationID != rec.Admission.Source.ConversationID || obs.Parent.StandingAgentID != rec.Admission.Source.StandingAgentID {
			return "", fmt.Errorf("retained child result identity is unavailable")
		}
		if _, exists := results[obs.ResultID]; exists {
			return "", fmt.Errorf("retained child result identity is ambiguous")
		}
		results[obs.ResultID] = obs
	}
	progress := make(map[seam.OpaqueID]childPublicationProgress, len(rec.PublicationProgress))
	for _, p := range rec.PublicationProgress {
		obs, exists := results[p.Publication.ResultID]
		if !exists || validateChildPublicationProgress(p, obs, rec.Admission.Producer) != nil {
			return "", fmt.Errorf("retained child publication progress is unavailable")
		}
		if _, exists := progress[obs.ResultID]; exists {
			return "", fmt.Errorf("retained child publication progress is ambiguous")
		}
		progress[obs.ResultID] = p
	}
	publications := make(map[seam.OpaqueID]seam.ChildResultPublication, len(rec.Publications)+len(progress))
	for _, pub := range rec.Publications {
		if pub.ResultID == "" {
			return "", fmt.Errorf("retained child publication identity is unavailable")
		}
		if _, exists := publications[pub.ResultID]; exists {
			return "", fmt.Errorf("retained child publication identity is ambiguous")
		}
		publications[pub.ResultID] = pub
	}
	for id, p := range progress {
		if pub, exists := publications[id]; exists && !reflect.DeepEqual(pub, p.Publication) {
			return "", fmt.Errorf("retained child publication evidence conflicts")
		}
		publications[id] = p.Publication
	}
	pending := false
	for id, pub := range publications {
		if err := ctx.Err(); err != nil {
			return "Child result delivery could not be verified. Inspect the parent conversation before sending it again.", nil
		}
		obs, exists := results[id]
		if !exists {
			return "", fmt.Errorf("retained child publication has no exact result")
		}
		if p, exists := progress[id]; exists && p.Phase == "prepared" {
			pending = true
			continue
		}
		confirmed, err := s.legacyChildPublicationDelivered(ctx, obs, pub)
		if err != nil {
			return "Child result delivery could not be verified. Inspect the parent conversation before sending it again.", nil
		}
		if !confirmed {
			return "Child result delivery is unconfirmed. Inspect the parent conversation before sending it again.", nil
		}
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
			return "Child result delivery could not be verified. Inspect the parent conversation before sending it again.", nil
		}
	}
	if pending {
		return "A retained child result is awaiting delivery. Inspect the parent conversation before taking further action.", nil
	}
	return "", nil
}
