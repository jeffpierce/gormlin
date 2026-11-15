package conversation

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// refuseRetainedChildSourceDeletion protects source evidence that child-result
// recovery still needs. The caller holds the target lifecycle lease, so a
// decision or admission cannot be appended to that target during inspection.
func (s *Store) refuseRetainedChildSourceDeletion(ctx context.Context, target seam.OpaqueID) error {
	if s.homes == nil || s.homes.Jobs == nil {
		return fmt.Errorf("child source ownership is unavailable")
	}
	jobs, err := s.homes.Jobs.ListRetainedStrict(childJobKind)
	if err != nil {
		return fmt.Errorf("check child source ownership: %w", err)
	}
	for _, job := range jobs {
		if err := ctx.Err(); err != nil {
			return err
		}
		var rec childOriginRecord
		if err := json.Unmarshal(job.Body, &rec); err != nil {
			return fmt.Errorf("read retained child assignment %s: %w", job.ID, err)
		}
		if err := validateArchiveChildRecord(job, rec); err != nil {
			return fmt.Errorf("validate retained child assignment %s: %w", job.ID, err)
		}
		scope, _, err := s.retainedDecisionScope(ctx, rec.Admission.Child)
		if err != nil {
			return fmt.Errorf("check child source lineage for %s: %w", job.ID, err)
		}
		if !scope[target] {
			continue
		}
		if job.State == jobfiles.StateRunning || job.State == jobfiles.StateHeld {
			return catalogError(seam.CodeConversationBusy, "child_source_work_active", "A child job is still active in this conversation's work history. Stop it or let it finish before deleting the conversation.")
		}
		// A successor can receive a new admission while only the target lease
		// is held. Do not erase a lineage link without fencing that owner too.
		if len(scope) != 1 {
			return catalogError(seam.CodeConversationBusy, "child_source_lineage_retained", "A retained child job still uses this conversation's continuation history. Keep the conversation until that child job can be safely removed.")
		}
		var page workReplayDecisionPage
		found := false
		err = s.scanDecisionPageConversation(ctx, target, rec.Admission.WorkOriginID, rec.Admission.Producer, true, &page, func(seam.ChildOutcomeSource) error {
			found = true
			return nil
		})
		if err != nil {
			return fmt.Errorf("check retained child source for %s: %w", job.ID, err)
		}
		if found || page.HasAdmission || page.AdmissionUnknown {
			return catalogError(seam.CodeConversationBusy, "child_source_evidence_retained", "A retained child job still needs this conversation's original work evidence. Keep the conversation until that child job can be safely removed.")
		}
	}
	return nil
}
