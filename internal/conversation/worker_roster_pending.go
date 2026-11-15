package conversation

import (
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A pending capture cannot establish the child's current job or result state.
// Preserve the immutable admission identity while making the uncertainty
// visible on this row, without withholding unrelated workers.
func pendingWorkerRosterRow(root string, row *seam.WorkerRosterRow) bool {
	err := checkPendingChildCaptureOrigin(root, row.WorkOriginID)
	if err == nil {
		return false
	}
	row.State = seam.WorkerRosterUnavailable
	row.Reason = "child_capture_reconciliation_pending"
	row.CurrentTarget, row.AcceptedAt, row.FinishedAt, row.ProviderWait = nil, nil, nil, nil
	row.OperationID, row.InvocationSequence, row.ActualModel = "", 0, ""
	row.RolloverPending, row.RolloverCommandID = false, ""
	var typed seam.TypedError
	if errors.As(err, &typed) {
		row.Error = &typed
	}
	return true
}

// Qualify the completed page at one pending-registry snapshot. Neither the
// registry lock nor this check spans roster reads or external callbacks.
func validateWorkerRosterPending(root string, assumed map[seam.OpaqueID]bool, rows []seam.WorkerRosterRow) error {
	childCapturePending.Lock()
	defer childCapturePending.Unlock()
	for id := range assumed {
		if childCapturePending.origins[pendingCaptureMapKey(root, id)] == nil {
			return fmt.Errorf("a pending worker assignment changed while the roster was read; refresh the worker list")
		}
	}
	for _, row := range rows {
		pending := childCapturePending.origins[pendingCaptureMapKey(root, row.WorkOriginID)] != nil
		shownPending := row.State == seam.WorkerRosterUnavailable && row.Reason == "child_capture_reconciliation_pending"
		if pending != shownPending {
			return fmt.Errorf("a worker capture changed while the roster was read; refresh the worker list")
		}
	}
	return nil
}
