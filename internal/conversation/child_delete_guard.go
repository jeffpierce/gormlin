package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// VerifyChildJobDeletion requires durable confirmation of the child's owed
// result before its only job-owned copy can be removed.
func (s *Store) VerifyChildJobDeletion(ctx context.Context, job jobfiles.Job) error {
	var rec childOriginRecord
	if err := json.Unmarshal(job.Body, &rec); err != nil {
		return fmt.Errorf("read retained child assignment: %w", err)
	}
	if err := validateArchiveChildRecord(job, rec); err != nil {
		return fmt.Errorf("validate retained child assignment: %w", err)
	}
	active, err := activeDispatchFor(ctx, rec.Admission.Child.ConversationID)
	if err != nil {
		return fmt.Errorf("check child activity: %w", err)
	}
	if active {
		return fmt.Errorf("the child still has an active turn")
	}
	if len(rec.Results) == 0 {
		return fmt.Errorf("the child's result disposition has not been captured")
	}
	_, chain, err := s.jobResultChain(ctx, rec.Admission.Destination)
	if err != nil {
		return fmt.Errorf("check child result destination: %w", err)
	}
	for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
		chain[i], chain[j] = chain[j], chain[i]
	}
	results := make(map[seam.OpaqueID]seam.ChildResultObservation, len(rec.Results))
	for _, obs := range rec.Results {
		results[obs.ResultID] = obs
	}
	quiet := make(map[seam.OpaqueID]childQuietResult, len(rec.Quiet))
	for _, q := range rec.Quiet {
		quiet[q.ResultID] = q
	}
	for _, obs := range rec.Results {
		if q, ok := quiet[obs.ResultID]; ok {
			if q.HookPending || q.FoldedInto == "" {
				return fmt.Errorf("child result %s still awaits its parent wake", obs.ResultID)
			}
			later, exists := results[q.FoldedInto]
			if !exists || later.ResultSequence <= obs.ResultSequence {
				return fmt.Errorf("child result %s has an unverified later wake", obs.ResultID)
			}
			folded := false
			for _, progress := range rec.PublicationProgress {
				if progress.Publication.ResultID == later.ResultID && slices.Contains(progress.Folded, obs.ResultID) {
					folded = true
					break
				}
			}
			if !folded {
				return fmt.Errorf("child result %s has no exact retained fold evidence", obs.ResultID)
			}
			continue
		}
		if err := s.verifyOriginalChildResult(ctx, rec, chain, obs); err != nil {
			return err
		}
	}
	// A capture can begin after the activity snapshot and before deletion,
	// including a later child turn after a quiet result. Until admission and
	// deletion share an owner fence, the absence of an in-flight capture is not
	// established by this snapshot.
	return fmt.Errorf("this version cannot yet verify that no child result is arriving during deletion; keep or archive the child job until safe deletion is available")
}

func (s *Store) verifyOriginalChildResult(ctx context.Context, rec childOriginRecord, chain []seam.OpaqueID, obs seam.ChildResultObservation) error {
	items := map[seam.OpaqueID]bool{}
	for _, pub := range rec.Publications {
		if pub.ResultID == obs.ResultID && pub.Wake.WorkOriginID != "" {
			items[pub.Wake.WorkOriginID] = true
		}
	}
	for _, progress := range rec.PublicationProgress {
		if progress.Publication.ResultID == obs.ResultID {
			if progress.HookPending || progress.Phase == "review" {
				return fmt.Errorf("child result %s still needs delivery reconciliation", obs.ResultID)
			}
			if progress.Publication.Wake.WorkOriginID != "" {
				items[progress.Publication.Wake.WorkOriginID] = true
			}
		}
	}
	disposition, err := s.archiveLineageChildEvidence(ctx, chain, obs.ResultID, items)
	if err != nil {
		return fmt.Errorf("check child result %s: %w", obs.ResultID, err)
	}
	if disposition != archiveChildOriginal {
		return fmt.Errorf("original child result %s has not been confirmed delivered", obs.ResultID)
	}
	return nil
}

// JobDeleted invalidates refusal pages even when an archived child is absent
// from the process-local roster. Its failure facts lived in this envelope.
func (s *Store) JobDeleted(job jobfiles.Job) {
	var rec childOriginRecord
	if json.Unmarshal(job.Body, &rec) != nil {
		return // deletion verification already required a readable body
	}
	parents := make(map[seam.OpaqueID]int64)
	for _, refusal := range rec.CaptureRefusals {
		if refusal.ParentConversationID != "" && refusal.Sequence > parents[refusal.ParentConversationID] {
			parents[refusal.ParentConversationID] = refusal.Sequence
		}
	}
	for parent, sequence := range parents {
		notifyState(seam.StateTopicCaptureRefusals, string(parent), sequence)
	}
}
