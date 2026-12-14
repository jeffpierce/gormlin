package conversation

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The wake admission and command are already in the queue. Preserve just
// the rest of the publication so an interrupted job write can be finished
// without reopening any transcript or allocating a second item.
type queuedJobResult struct {
	Source    seam.JobTarget `json:"source"`
	ReceiptID seam.OpaqueID  `json:"receipt_id"`
	CreatedAt time.Time      `json:"created_at"`
}

func (r *inboxReplay) publication() seam.JobResultPublication {
	return seam.JobResultPublication{ResultID: r.Admission.CommandID, ReceiptID: r.Job.ReceiptID,
		Wake: *r.Admission, CreatedAt: r.Job.CreatedAt}
}

func (s *Store) queuedJobPublication(id seam.OpaqueID) (seam.JobResultPublication, bool) {
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, row := range f.inbox {
		if r := row.replay; r != nil && r.Job != nil && r.Admission != nil && r.Admission.CommandID == id {
			return r.publication(), true
		}
	}
	return seam.JobResultPublication{}, false
}

func (s *Store) enrollInboxResult(ctx context.Context, replay *inboxReplay) error {
	if replay.Admission == nil {
		return fmt.Errorf("inbox job %s is missing its wake", replay.Job.Source.JobID)
	}
	if s.enrollJobResult == nil {
		return fmt.Errorf("inbox job %s has no job owner", replay.Job.Source.JobID)
	}
	return s.enrollJobResult(ctx, replay.Job.Source, replay.publication())
}
