package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadJobResultChildParent uses the child's retained result as its exact end
// marker. Absence or mismatched operation identity is unreadable, not ended.
func (s *Store) ReadJobResultChildParent(ctx context.Context, origin, operation seam.OpaqueID) (seam.JobResultParentStatus, bool, error) {
	if err := ctx.Err(); err != nil {
		return seam.JobResultParentStatus{}, false, err
	}
	record, found, err := s.childOrigin(origin)
	if err != nil || !found {
		return seam.JobResultParentStatus{}, found, err
	}
	if record.Admission.WorkOriginID != origin || record.Admission.OperationID != operation {
		return seam.JobResultParentStatus{State: seam.JobResultParentUnreadable, Cause: "child_operation_identity_mismatch"}, true, nil
	}
	for _, result := range record.Results {
		if result.ChildWorkOriginID == origin && result.Source.OperationID == operation && result.ResultID != "" && result.ReceiptID != "" {
			return seam.JobResultParentStatus{State: seam.JobResultParentEnded, EvidenceSource: "child_result", WorkOriginID: origin}, true, nil
		}
	}
	return seam.JobResultParentStatus{State: seam.JobResultParentUnreadable, Cause: "child_end_marker_missing", WorkOriginID: origin}, true, nil
}
