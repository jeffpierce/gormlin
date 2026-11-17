package conversation

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// archiveChildWork reads the retained snapshot without adding archived children
// to the active roster. Consumption is proven by the parent transcript, not by
// publication alone. lineage runs from the target back to its oldest predecessor.
func (s *Store) archiveChildWork(ctx context.Context, jobs []jobfiles.Job, lineage []seam.OpaqueID) ([]string, error) {
	owners := make(map[seam.OpaqueID]int, len(lineage))
	for index, id := range lineage {
		owners[id] = index
	}
	var items []string
	for _, job := range jobs {
		if job.Kind != childJobKind {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var rec childOriginRecord
		if err := json.Unmarshal(job.Body, &rec); err != nil {
			return nil, fmt.Errorf("read retained child job %s: %w", job.ID, err)
		}
		if err := validateArchiveChildRecord(job, rec); err != nil {
			return nil, fmt.Errorf("validate retained child job %s: %w", job.ID, err)
		}
		ownerIndex, inScope := owners[rec.Admission.Destination.ConversationID]
		if !inScope || rec.RestartSettled != nil { // a child settled at a start owes its parent nothing
			continue
		}
		title := job.Title
		if title == "" {
			title = job.ID
		}
		if job.State == jobfiles.StateRunning || job.State == jobfiles.StateHeld {
			items = append(items, fmt.Sprintf("the child agent job %q (%s)", title, job.State))
		}
		if job.State == jobfiles.StateInterrupted && len(rec.Results) == 0 && rec.Delivery != nil {
			items = append(items, fmt.Sprintf("the child agent job %q, whose interrupted result remains to be captured", title))
		}
		quiet := make(map[seam.OpaqueID]childQuietResult, len(rec.Quiet))
		for _, q := range rec.Quiet {
			quiet[q.ResultID] = q
		}
		progress := make(map[seam.OpaqueID]childPublicationProgress, len(rec.PublicationProgress))
		for _, p := range rec.PublicationProgress {
			progress[p.Publication.ResultID] = p
		}
		for _, obs := range rec.Results {
			q, hasQuiet := quiet[obs.ResultID]
			p, hasProgress := progress[obs.ResultID]
			if (hasQuiet && q.HookPending) || (hasProgress && (p.HookPending || p.Phase == "review")) {
				items = append(items, fmt.Sprintf("the child agent job %q, whose result %s needs delivery reconciliation", title, obs.ResultID))
				continue
			}
			if obs.Source.Kind == childSourceNativeAbandon || obs.Source.Kind == childSourceOrdinaryAbandon || hasQuiet {
				continue
			}
			publicationItems := map[seam.OpaqueID]bool{}
			for _, pub := range rec.Publications {
				if pub.ResultID == obs.ResultID && pub.Wake.WorkOriginID != "" {
					publicationItems[pub.Wake.WorkOriginID] = true
				}
			}
			if hasProgress && p.Publication.Wake.WorkOriginID != "" {
				publicationItems[p.Publication.Wake.WorkOriginID] = true
			}
			disposition, err := s.archiveLineageChildEvidence(ctx, lineage[:ownerIndex+1], obs.ResultID, publicationItems)
			if err != nil {
				return nil, fmt.Errorf("check child job %s result %s delivery: %w", job.ID, obs.ResultID, err)
			}
			if disposition == archiveChildReplacement {
				childLog(s).Info("conversation.archive.child_result_replaced", "module", "conversation", "job_id", job.ID, "result_id", obs.ResultID, "effect", "a committed operator replacement was consumed; original child content was not delivered")
				continue
			}
			if disposition == archiveChildOriginal {
				continue
			}
			held, err := s.HoldsInboxSource(ctx, obs.Parent.ConversationID, restartSourceRefPrefix+string(obs.ResultID))
			if err != nil {
				return nil, fmt.Errorf("check child job %s result %s delivery: %w", job.ID, obs.ResultID, err)
			}
			if held {
				return nil, fmt.Errorf("child job %s result %s has source evidence outside the validated lineage; its original or replacement content is unconfirmed", job.ID, obs.ResultID)
			}
			items = append(items, fmt.Sprintf("the child agent job %q, whose result %s has not been confirmed delivered", title, obs.ResultID))
		}
	}
	return items, nil
}

func archiveChildCoordinateValid(c seam.ConversationCoordinate) bool {
	return boundedIdentity(string(c.ConversationID), 512) && boundedIdentity(string(c.StandingAgentID), 512) &&
		boundedIdentity(string(c.HeadID), 512) && c.Generation >= 0
}

// validateArchiveChildRecord rejects evidence whose owner or result cannot be
// safely attributed; an unreadable unrelated assignment is not absence proof.
func validateArchiveChildRecord(job jobfiles.Job, rec childOriginRecord) error {
	switch job.State {
	case jobfiles.StateRunning, jobfiles.StateHeld, jobfiles.StateDone, jobfiles.StateFailed, jobfiles.StateCancelled, jobfiles.StateInterrupted:
	default:
		return fmt.Errorf("unknown child job state %q", job.State)
	}
	a, cmd := rec.Admission, rec.Command.ChildCreateCommand
	if a.SchemaVersion != seam.ChildAdmissionSchema || string(a.WorkOriginID) != job.ID ||
		!boundedIdentity(string(a.WorkOriginID), 512) || !boundedIdentity(string(a.CommandID), 512) ||
		!boundedIdentity(string(a.OperationID), 512) || !boundedIdentity(string(a.ReceiptID), 512) ||
		!validProducerIdentity(a.Producer) || !archiveChildCoordinateValid(a.Source) || !archiveChildCoordinateValid(a.Destination) ||
		!archiveChildCoordinateValid(a.Child) || a.Source != a.Destination ||
		a.Producer.ConversationID != a.Source.ConversationID || a.Producer.StandingAgentID != a.Source.StandingAgentID ||
		cmd.CommandID != a.CommandID || cmd.Source != a.Source || cmd.Destination != a.Destination ||
		cmd.ProducerRevision != a.ProducerRevision || job.Owner.ConversationID != string(a.Source.ConversationID) {
		return fmt.Errorf("admission identity or parent coordinates are inconsistent")
	}
	if rec.Delivery != nil && (rec.Delivery.WorkOriginID != a.WorkOriginID || rec.Delivery.ProducerRevision != a.ProducerRevision) {
		return fmt.Errorf("delivery enrollment names a different child")
	}
	results := make(map[seam.OpaqueID]seam.ChildResultObservation, len(rec.Results))
	for _, obs := range rec.Results {
		if obs.SchemaVersion != seam.ChildResultSchema || !boundedIdentity(string(obs.ResultID), 512) ||
			!boundedIdentity(string(obs.ReceiptID), 512) || obs.ResultSequence < 1 || obs.ChildWorkOriginID != a.WorkOriginID ||
			obs.Producer != a.Producer || obs.Child != a.Child || obs.Parent != a.Destination || !validChildOutcome(obs.Outcome) {
			return fmt.Errorf("result %s has inconsistent identity, parent, child, producer or outcome", obs.ResultID)
		}
		if err := validateChildResultSource(obs.Source); err != nil {
			return fmt.Errorf("result %s source: %w", obs.ResultID, err)
		}
		if _, exists := results[obs.ResultID]; exists {
			return fmt.Errorf("result %s is duplicated", obs.ResultID)
		}
		results[obs.ResultID] = obs
	}
	quietSeen := make(map[seam.OpaqueID]bool, len(rec.Quiet))
	for _, q := range rec.Quiet {
		if _, exists := results[q.ResultID]; !exists || q.ChildWorkOriginID != a.WorkOriginID || q.ReceiptID == "" || quietSeen[q.ResultID] {
			return fmt.Errorf("quiet disposition for result %s is inconsistent", q.ResultID)
		}
		quietSeen[q.ResultID] = true
	}
	pubSeen := make(map[seam.OpaqueID]bool, len(rec.Publications))
	for _, pub := range rec.Publications {
		obs, exists := results[pub.ResultID]
		if !exists || pub.SchemaVersion != seam.ChildResultPublicationSchema || pub.ResultReceiptID != obs.ReceiptID || pub.ReceiptID == "" || pubSeen[pub.ResultID] {
			return fmt.Errorf("publication for result %s is inconsistent", pub.ResultID)
		}
		pubSeen[pub.ResultID] = true
	}
	progressSeen := make(map[seam.OpaqueID]bool, len(rec.PublicationProgress))
	for _, p := range rec.PublicationProgress {
		obs, exists := results[p.Publication.ResultID]
		if !exists || progressSeen[p.Publication.ResultID] {
			return fmt.Errorf("publication progress for result %s is inconsistent", p.Publication.ResultID)
		}
		if err := validateChildPublicationProgress(p, obs, a.Producer); err != nil {
			return fmt.Errorf("publication progress for result %s: %w", p.Publication.ResultID, err)
		}
		progressSeen[p.Publication.ResultID] = true
	}
	return nil
}
