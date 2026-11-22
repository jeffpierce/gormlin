package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type retryReceipts struct {
	retainedNative, returnedNative     *seam.DAGNativeAbandonRetryReceipt
	retainedOrdinary, returnedOrdinary *seam.DAGOrdinaryOrphanRetryReceipt
	direct                             string // a direct retry's kind; its acknowledgement is recorded on the new attempt
	by                                 ruler
}

func detachRetryCommand(cmd seam.DAGTaskCommand) (seam.DAGTaskCommand, retryReceipts, error) {
	var receipts retryReceipts
	var err error
	receipts.retainedNative, err = cloneNativeRetryReceipt(nativeRetryReceipt(cmd))
	if err != nil {
		return cmd, receipts, err
	}
	receipts.returnedNative, err = cloneNativeRetryReceipt(receipts.retainedNative)
	if err != nil {
		return cmd, receipts, err
	}
	if receipts.retainedNative != nil {
		cmd.Recovery = receipts.retainedNative.Recovery
	}
	receipts.retainedOrdinary = ordinaryRetryReceipt(cmd)
	if receipts.retainedOrdinary != nil {
		copy := *receipts.retainedOrdinary
		receipts.returnedOrdinary = &copy
	}
	return cmd, receipts, nil
}

func (s *Store) recordRetryReceipt(ctx context.Context, cmd seam.DAGTaskCommand, attemptID, oldID seam.OpaqueID, receipts retryReceipts, result ...seam.DAGMutation) error {
	return s.admissionMutate(ctx, cmd.RunID, func(r *runDoc) error {
		_, a := r.attempt(attemptID)
		if a == nil {
			return invalid("attempt_missing", "The retry attempt was not recorded.")
		}
		a.NativeRetry, a.OrdinaryRetry = receipts.retainedNative, receipts.retainedOrdinary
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
