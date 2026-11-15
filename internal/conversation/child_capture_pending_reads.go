package conversation

import "github.com/jeffpierce/gormlin/internal/seam"

// Visibility readers never wait while holding another owner's lock. A pending
// write is not a missing result, nor a safely published result.
func checkPendingChildCaptureOrigin(root string, origin seam.OpaqueID) error {
	childCapturePending.Lock()
	defer childCapturePending.Unlock()
	if childCapturePending.origins[pendingCaptureMapKey(root, origin)] != nil {
		return pendingCaptureConflict()
	}
	return nil
}

func checkPendingChildCapturesForHome(root string) error {
	childCapturePending.Lock()
	defer childCapturePending.Unlock()
	for _, entry := range childCapturePending.origins {
		if entry.root == root {
			return pendingCaptureConflict()
		}
	}
	return nil
}

func checkPendingChildCaptureResult(root string, result seam.OpaqueID) error {
	childCapturePending.Lock()
	defer childCapturePending.Unlock()
	for _, entry := range childCapturePending.origins {
		if entry.root == root && entry.resultID == result {
			return pendingCaptureConflict()
		}
	}
	return nil
}

func checkPendingChildCaptureOperation(root string, operation seam.OpaqueID) error {
	childCapturePending.Lock()
	defer childCapturePending.Unlock()
	for _, entry := range childCapturePending.origins {
		if entry.root == root && operation != "" && (entry.command.Source.OperationID == operation || entry.originalOp == operation) {
			return pendingCaptureConflict()
		}
	}
	return nil
}

func checkPendingChildCapturesForProducer(root string, producer seam.WorkProducerIdentity) error {
	childCapturePending.Lock()
	defer childCapturePending.Unlock()
	for _, entry := range childCapturePending.origins {
		if entry.root == root && entry.producer == producer {
			return pendingCaptureConflict()
		}
	}
	return nil
}
