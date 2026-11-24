package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type retryReceipts struct {
	retainedNative, returnedNative *seam.DAGNativeAbandonRetryReceipt
	direct                         string // a direct retry's kind; its acknowledgement is recorded on the new attempt
	by                             ruler
}

// Keep the retained action and the reply independent of the caller.
func detachRetryReceipt(receipt *seam.DAGNativeAbandonRetryReceipt) (retryReceipts, error) {
	var receipts retryReceipts
	var err error
	receipts.retainedNative, err = cloneNativeRetryReceipt(receipt)
	if err != nil {
		return receipts, err
	}
	receipts.returnedNative, err = cloneNativeRetryReceipt(receipts.retainedNative)
	return receipts, err
}

func (s *Store) recordRetryReceipt(ctx context.Context, cmd seam.DAGTaskCommand, attemptID, oldID seam.OpaqueID, receipts retryReceipts, result ...seam.DAGMutation) error {
	return s.admissionMutate(ctx, cmd.RunID, func(r *runDoc) error {
		_, a := r.attempt(attemptID)
		if a == nil {
			return invalid("attempt_missing", "The retry attempt was not recorded.")
		}
		a.NativeRetry = receipts.retainedNative
		r.appendLog("attempt_retried", string(cmd.TaskID), string(a.ID), string(oldID), "")
		if receipts.direct != "" {
			note := directRetryNote(receipts.direct, oldID)
			a.Operator = ruling(cmd, receipts.by, note)
			r.appendLog("retry_acknowledged", string(cmd.TaskID), string(a.ID), "by "+rulerLabel(receipts.by.Actor)+": "+note, "")
			if receipts.direct == directDispatchStalled {
				stopStalledPredecessor(r, cmd.TaskID, oldID)
			}
		}
		r.touch()
		if len(result) != 0 {
			attachControlReplayMarker(ctx, r, result[0])
		}
		return nil
	})
}
