package conversation

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func readWorkOperatorStopTx(ctx context.Context, q catalogReader, p *WorkProducer, origin seam.OpaqueID) (*seam.WorkOperatorStopReceipt, error) {
	return readWorkOperatorStopForIdentityTx(ctx, q, p.identity, origin)
}

// readWorkOperatorStopForIdentityTx returns the operator stop recorded for an
// origin in this process, if any. A stop whose child has since been invoked
// again is refused rather than shown against the wrong run.
func readWorkOperatorStopForIdentityTx(ctx context.Context, q catalogReader, identity seam.WorkProducerIdentity, origin seam.OpaqueID, _ ...*TranscriptFiles) (*seam.WorkOperatorStopReceipt, error) {
	key, err := producerKey(identity)
	if err != nil {
		return nil, err
	}
	work.mu.Lock()
	entry, ok := work.stops[origin]
	work.mu.Unlock()
	if !ok || entry.key != key {
		return nil, nil
	}
	receipt := entry.receipt
	latest, err := readLatestWorkInvocationTx(ctx, q, key, origin)
	if err != nil {
		return nil, err
	}
	if receipt.LatestOperationID != seam.OpaqueID(latest.OperationID) || receipt.InvocationSequence != latest.Invocation.Sequence {
		return nil, admissionProtocol("work_operator_stop_latest", "The child invocation changed after its operator stop was recorded.")
	}
	return &receipt, nil
}

func requireNoWorkOperatorStop(_ context.Context, _ catalogReader, origin seam.OpaqueID) error {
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

func (s *Store) recordWorkOperatorStop(ctx context.Context, p *WorkProducer, origin seam.OpaqueID) (seam.WorkOperatorStopReceipt, seam.WorkInvocation, bool, error) {
	var zero seam.WorkOperatorStopReceipt
	var invocation seam.WorkInvocation
	if err := p.validFor(s); err != nil {
		return zero, invocation, false, err
	}
	key, err := producerKey(p.identity)
	if err != nil {
		return zero, invocation, false, err
	}
	workAdmitMu.Lock()
	defer workAdmitMu.Unlock()
	if saved, readErr := readWorkOperatorStopTx(ctx, nil, p, origin); readErr != nil {
		return zero, invocation, false, readErr
	} else if saved != nil {
		latest, e := readLatestWorkInvocationTx(ctx, nil, key, origin)
		if e != nil {
			return zero, invocation, false, e
		}
		if err = readOriginalWorkResultTx(ctx, nil, &latest); err != nil {
			return zero, invocation, false, err
		}
		return *saved, latest.Invocation, true, nil
	}
	evidence, err := s.childOriginEvidenceTx(ctx, nil, p, origin)
	if err != nil {
		return zero, invocation, false, err
	}
	latest, err := readLatestWorkInvocationTx(ctx, nil, key, origin)
	if err != nil {
		return zero, invocation, false, err
	}
	if err = readOriginalWorkResultTx(ctx, nil, &latest); err != nil {
		return zero, invocation, false, err
	}
	if latest.Invocation.Result != nil {
		if latest.Invocation.Result.Outcome != seam.OutcomeCompleted {
			return zero, latest.Invocation, false, nil
		}
		command, found, rerr := joinRolloverCommandBySource(ctx, seam.OpaqueID(latest.OperationID))
		if rerr != nil {
			return zero, invocation, false, rerr
		}
		if !found {
			return zero, latest.Invocation, false, nil
		}
		rollover, rerr := readContextRolloverTx(ctx, nil, command)
		if rerr != nil {
			return zero, invocation, false, rerr
		}
		if rollover.Phase != "started" && rollover.Phase != "handoff_ready" && rollover.Phase != "committed" {
			return zero, invocation, false, admissionProtocol("work_operator_stop_rollover", "The latest rollover phase is invalid.")
		}
	}
	revision, known := workOriginRevision(origin)
	if !known {
		return zero, invocation, false, conversationMissing("work_origin_missing")
	}
	if err = qualifyChildStopProducer(ctx, nil, p, revision); err != nil {
		return zero, invocation, false, err
	}
	requestID := seam.NewOpaqueID()
	if err = checkChildResultCommandCollision(ctx, nil, requestID); err != nil {
		return zero, invocation, false, err
	}
	receipt := seam.WorkOperatorStopReceipt{SchemaVersion: seam.WorkOperatorStopSchema, StopID: seam.NewOpaqueID(), CommandID: requestID,
		WorkOriginID: origin, Producer: p.identity, Child: evidence.Receipt.Child, Parent: evidence.Receipt.Destination,
		LatestOperationID: seam.OpaqueID(latest.OperationID), InvocationSequence: latest.Invocation.Sequence, CreatedAt: time.Now().UTC()}
	work.mu.Lock()
	work.stops[origin] = workStopEntry{key: key, receipt: receipt}
	work.mu.Unlock()
	s.log.Info("conversation.work.operator_stop_recorded", "module", "conversation", "work_origin_id", origin, "stop_id", receipt.StopID,
		"latest_operation_id", receipt.LatestOperationID, "invocation_sequence", receipt.InvocationSequence)
	return receipt, latest.Invocation, false, nil
}
