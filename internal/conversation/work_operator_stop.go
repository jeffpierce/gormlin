package conversation

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func readWorkOperatorStopTx(ctx context.Context, p *WorkProducer, origin seam.OpaqueID) (*seam.WorkOperatorStopReceipt, error) {
	return readWorkOperatorStopForIdentityTx(ctx, p.identity, origin)
}

// readWorkOperatorStopForIdentityTx returns the operator stop recorded for an
// origin in this process, if any. A stop whose child has since been invoked
// again is refused rather than shown against the wrong run.
func readWorkOperatorStopForIdentityTx(ctx context.Context, identity seam.WorkProducerIdentity, origin seam.OpaqueID, _ ...*TranscriptFiles) (*seam.WorkOperatorStopReceipt, error) {
	work.mu.Lock()
	entry, ok := work.stops[origin]
	work.mu.Unlock()
	if !ok {
		return nil, nil
	}
	receipt := entry.receipt
	latest, err := readLatestWorkInvocationTx(ctx, origin)
	if err != nil {
		return nil, err
	}
	if receipt.LatestOperationID != seam.OpaqueID(latest.OperationID) || receipt.InvocationSequence != latest.Invocation.Sequence {
		return nil, admissionProtocol("work_operator_stop_latest", "The child invocation changed after its operator stop was recorded.")
	}
	return &receipt, nil
}

func requireNoWorkOperatorStop(_ context.Context, origin seam.OpaqueID) error {
	work.mu.Lock()
	_, stopped := work.stops[origin]
	work.mu.Unlock()
	if stopped {
		return workOriginStopRefusal()
	}
	return nil
}

func workOriginStopRefusal() error {
	return seam.TypedError{Code: seam.CodeCancelled, Phase: seam.PhaseCancellation, Retryability: seam.RetryNever,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message: "The child work run has an operator stop intent.", UnderlyingCause: seam.UnderlyingCause{
			Source: "internal/conversation", Type: "work_origin_operator_stop"}}
}

func (s *Store) recordWorkOperatorStop(ctx context.Context, p *WorkProducer, origin seam.OpaqueID) (seam.WorkOperatorStopReceipt, seam.WorkInvocation, error) {
	var zero seam.WorkOperatorStopReceipt
	var invocation seam.WorkInvocation
	if err := p.validFor(s); err != nil {
		return zero, invocation, err
	}
	workAdmitMu.Lock()
	defer workAdmitMu.Unlock()
	if saved, readErr := readWorkOperatorStopTx(ctx, p, origin); readErr != nil {
		return zero, invocation, readErr
	} else if saved != nil {
		latest, e := readLatestWorkInvocationTx(ctx, origin)
		if e != nil {
			return zero, invocation, e
		}
		if err := readOriginalWorkResultTx(ctx, &latest); err != nil {
			return zero, invocation, err
		}
		return *saved, latest.Invocation, nil
	}
	evidence, err := s.childOriginEvidenceTx(ctx, p, origin)
	if err != nil {
		return zero, invocation, err
	}
	latest, err := readLatestWorkInvocationTx(ctx, origin)
	if err != nil {
		return zero, invocation, err
	}
	if err = readOriginalWorkResultTx(ctx, &latest); err != nil {
		return zero, invocation, err
	}
	if latest.Invocation.Result != nil {
		if latest.Invocation.Result.Outcome != seam.OutcomeCompleted {
			return zero, latest.Invocation, nil
		}
		command, found, rerr := joinRolloverCommandBySource(ctx, seam.OpaqueID(latest.OperationID))
		if rerr != nil {
			return zero, invocation, rerr
		}
		if !found {
			return zero, latest.Invocation, nil
		}
		rollover, rerr := readContextRolloverTx(ctx, command)
		if rerr != nil {
			return zero, invocation, rerr
		}
		if rollover.Phase != "started" && rollover.Phase != "handoff_ready" && rollover.Phase != "committed" {
			return zero, invocation, admissionProtocol("work_operator_stop_rollover", "The latest rollover phase is invalid.")
		}
	}
	revision, known := workOriginRevision(origin)
	if !known {
		return zero, invocation, conversationMissing("work_origin_missing")
	}
	if err = qualifyChildStopProducer(ctx, p, revision); err != nil {
		return zero, invocation, err
	}
	requestID := seam.NewOpaqueID()
	if err = checkChildResultCommandCollision(ctx, requestID); err != nil {
		return zero, invocation, err
	}
	receipt := seam.WorkOperatorStopReceipt{SchemaVersion: seam.WorkOperatorStopSchema, StopID: seam.NewOpaqueID(), CommandID: requestID,
		WorkOriginID: origin, Producer: p.identity, Child: evidence.Receipt.Child, Parent: evidence.Receipt.Destination,
		LatestOperationID: seam.OpaqueID(latest.OperationID), InvocationSequence: latest.Invocation.Sequence, CreatedAt: time.Now().UTC()}
	work.mu.Lock()
	work.stops[origin] = workStopEntry{receipt: receipt}
	work.mu.Unlock()
	s.log.Info("conversation.work.operator_stop_recorded", "module", "conversation", "work_origin_id", origin, "stop_id", receipt.StopID,
		"latest_operation_id", receipt.LatestOperationID, "invocation_sequence", receipt.InvocationSequence)
	return receipt, latest.Invocation, nil
}
