package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// VerifyChildJobDeletion is the child half of deleting a Jobs run. A child
// result that was never delivered to its parent does not hold the deletion: the
// child's own job file keeps the result, and the log names what was undelivered.
// Only a child that is still running a turn, or a record that cannot be read,
// stops it. An unattended delete (the storage sweep, jobfiles.UnattendedDelete) is
// stricter: a result that cannot be shown to have reached its parent refuses it, because
// a timer must never remove the only copy; a person's own delete stays log-only.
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
		return seam.TypedError{Code: seam.CodeJobDenied, CauseType: seam.RefusalBusy, Message: "The child still has an active turn."}
	}
	undelivered := s.undeliveredChildResults(ctx, rec)
	if len(undelivered) > 0 && jobfiles.UnattendedDelete(ctx) {
		return fmt.Errorf("the child's result is still owed to its parent, so it is kept: %s", strings.Join(undelivered, "; "))
	}
	if len(undelivered) > 0 && s.log != nil {
		s.log.Info("conversation.child.job_delete_undelivered_results", "module", "conversation", "job_id", job.ID,
			"child_conversation_id", rec.Admission.Child.ConversationID, "undelivered_results", len(undelivered),
			"detail", strings.Join(undelivered, "; "),
			"effect", "the run is deleted anyway; the child's job file still holds the result")
	}
	return nil
}

// undeliveredChildResults names each result of the child whose delivery to its
// parent cannot be shown, with the reason. It reads evidence only; every read
// failure is itself reported as a reason.
func (s *Store) undeliveredChildResults(ctx context.Context, rec childOriginRecord) []string {
	if len(rec.Results) == 0 {
		return nil
	}
	_, chain, err := s.jobResultChain(ctx, rec.Admission.Destination)
	if err != nil {
		return []string{fmt.Sprintf("destination chain unreadable: %v", err)}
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
	var out []string
	for _, obs := range rec.Results {
		if q, ok := quiet[obs.ResultID]; ok {
			if q.HookPending || q.FoldedInto == "" {
				out = append(out, fmt.Sprintf("result %s: recorded quiet, no parent wake has carried it yet", obs.ResultID))
				continue
			}
			later, exists := results[q.FoldedInto]
			if !exists || later.ResultSequence <= obs.ResultSequence {
				out = append(out, fmt.Sprintf("result %s: folded into %s, which is not a later result", obs.ResultID, q.FoldedInto))
			}
			continue
		}
		if reason := s.undeliveredOriginalResult(ctx, rec, chain, obs); reason != "" {
			out = append(out, fmt.Sprintf("result %s: %s", obs.ResultID, reason))
		}
	}
	return out
}

// undeliveredOriginalResult returns why obs is not shown delivered, or "".
func (s *Store) undeliveredOriginalResult(ctx context.Context, rec childOriginRecord, chain []seam.OpaqueID, obs seam.ChildResultObservation) string {
	items := map[seam.OpaqueID]bool{}
	for _, pub := range rec.Publications {
		if pub.ResultID == obs.ResultID && pub.Wake.WorkOriginID != "" {
			items[pub.Wake.WorkOriginID] = true
		}
	}
	for _, progress := range rec.PublicationProgress {
		if progress.Publication.ResultID == obs.ResultID {
			if progress.HookPending || progress.Phase == "review" {
				return fmt.Sprintf("publication is still in phase %q", progress.Phase)
			}
			if progress.Publication.Wake.WorkOriginID != "" {
				items[progress.Publication.Wake.WorkOriginID] = true
			}
		}
	}
	evidence, err := s.archiveLineageChildEvidence(ctx, chain, obs.ResultID, items)
	if err != nil {
		return fmt.Sprintf("delivery evidence unreadable: %v", err)
	}
	if evidence.disposition == archiveChildOriginal {
		return ""
	}
	if evidence.undelivered != "" {
		return evidence.undelivered
	}
	return "no committed delivery to the parent found"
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
