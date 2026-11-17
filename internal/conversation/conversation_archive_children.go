package conversation

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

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
