package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// DeliverHeldJobResult queues the retained terminal result as a host-authored
// ordinary inbox item. ItemID is persisted by the job owner before this call,
// so an uncertain reply replays the same inbox identity.
func (s *Store) DeliverHeldJobResult(ctx context.Context, record seam.JobResultOutboxRecord, itemID seam.OpaqueID) (seam.InboxItem, error) {
	if itemID == "" || record.ResultID == "" || record.Result.Source.JobID == "" {
		return seam.InboxItem{}, admissionProtocol("job_result_manual_identity", "The held result delivery identity is incomplete.")
	}
	content, err := jobResultInput(record.Result)
	if err != nil {
		return seam.InboxItem{}, err
	}
	parent, _, err := s.jobResultChain(ctx, record.Result.Parent.Conversation)
	if err != nil {
		return seam.InboxItem{}, err
	}
	return s.SubmitInbox(ctx, seam.InboxSubmit{
		AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: parent.ConversationID},
		ItemID:               itemID, Content: content, Mode: "accumulate", HostAuthored: true,
		HostSourceRef: jobs.JobResultSourceRef(record.Result.Source.JobID),
	})
}

var _ seam.JobResultManualInbox = (*Store)(nil)
