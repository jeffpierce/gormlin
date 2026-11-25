package conversation

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func readWorkOperatorStop(ctx context.Context, p *WorkProducer, origin seam.OpaqueID) (*seam.WorkOperatorStopReceipt, error) {
	return readWorkOperatorStopForIdentity(ctx, p.identity, origin)
}

// readWorkOperatorStopForIdentity returns the operator stop recorded for an
// origin in this process, if any. A stop whose child has since been invoked
// again is refused rather than shown against the wrong run.
func readWorkOperatorStopForIdentity(ctx context.Context, identity seam.WorkProducerIdentity, origin seam.OpaqueID, _ ...*TranscriptFiles) (*seam.WorkOperatorStopReceipt, error) {
	work.mu.Lock()
	entry, ok := work.stops[origin]
	work.mu.Unlock()
	if !ok {
		return nil, nil
	}
	receipt := entry.receipt
	if receipt.Producer != identity {
		return nil, admissionProtocol("child_result_producer_mismatch", "The child assignment belongs to a different work producer.")
	}
	latest, err := readLatestWorkInvocation(ctx, origin)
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

func (s *Store) recordWorkOperatorStop(ctx context.Context, p *WorkProducer, admission seam.ChildAdmission) (seam.WorkOperatorStopReceipt, seam.WorkInvocation, error) {
	origin := admission.WorkOriginID
	var zero seam.WorkOperatorStopReceipt
	var invocation seam.WorkInvocation
	if err := p.validFor(s); err != nil {
		return zero, invocation, err
	}
	registered, err := loadOriginForIdentity(ctx, p.identity, origin)
	if err != nil {
		return zero, invocation, err
	}
	revision, known := workOriginRevision(origin)
	if !known || revision != admission.ProducerRevision || registered.kind != "child" || registered.operationID != admission.OperationID {
		return zero, invocation, admissionProtocol("child_stop_admission_identity", "The live work origin does not match the child assignment.")
	}
	if saved, readErr := readWorkOperatorStop(ctx, p, origin); readErr != nil {
		return zero, invocation, readErr
	} else if saved != nil {
		latest, e := readLatestWorkInvocation(ctx, origin)
		if e != nil {
			return zero, invocation, e
		}
		if err := readOriginalWorkResult(ctx, &latest); err != nil {
			return zero, invocation, err
		}
		return *saved, latest.Invocation, nil
	}
	if err := qualifyChildStopProducer(ctx, p, admission.ProducerRevision); err != nil {
		return zero, invocation, err
	}
	requestID := seam.NewOpaqueID()
	if err := checkChildResultCommandCollision(ctx, requestID); err != nil {
		return zero, invocation, err
	}
	receipt, latest, err := func() (seam.WorkOperatorStopReceipt, seam.WorkInvocation, error) {
		b := workAdmissionBoundaryFor(origin)
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.pending != nil {
			return zero, invocation, unsettledWorkAdmission(b.pending.operation, errors.New("the child admission is still settling"))
		}
		if saved, readErr := readWorkOperatorStop(ctx, p, origin); readErr != nil {
			return zero, invocation, readErr
		} else if saved != nil {
			latest, e := readLatestWorkInvocation(ctx, origin)
			if e == nil {
				e = readOriginalWorkResult(ctx, &latest)
			}
			return *saved, latest.Invocation, e
		}
		latest, e := readLatestWorkInvocation(ctx, origin)
		if e != nil {
			return zero, invocation, e
		}
		if e = readOriginalWorkResult(ctx, &latest); e != nil {
			return zero, invocation, e
		}
		if latest.Invocation.WorkOriginID != origin || latest.Invocation.Accepted.OperationID == "" ||
			latest.Invocation.Accepted.OperationID != seam.OpaqueID(latest.OperationID) {
			return zero, invocation, admissionProtocol("work_operator_stop_latest", "The latest invocation does not match the requested child.")
		}
		if latest.Invocation.Result != nil {
			if latest.Invocation.Result.OperationID != latest.Invocation.Accepted.OperationID || !validChildOutcome(latest.Invocation.Result.Outcome) {
				return zero, invocation, admissionProtocol("work_operator_stop_result", "The latest result does not match the requested child.")
			}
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
			rollover, rerr := readContextRollover(ctx, command)
			if rerr != nil {
				return zero, invocation, rerr
			}
			if rollover.Phase != "started" && rollover.Phase != "handoff_ready" && rollover.Phase != "committed" {
				return zero, invocation, admissionProtocol("work_operator_stop_rollover", "The latest rollover phase is invalid.")
			}
		}
		receipt := seam.WorkOperatorStopReceipt{SchemaVersion: seam.WorkOperatorStopSchema, StopID: seam.NewOpaqueID(), CommandID: requestID,
			WorkOriginID: origin, Producer: p.identity, Child: admission.Child, Parent: admission.Destination,
			LatestOperationID: seam.OpaqueID(latest.OperationID), InvocationSequence: latest.Invocation.Sequence, CreatedAt: time.Now().UTC()}
		mark := stopJournalMark(receipt.LatestOperationID)
		work.mu.Lock()
		work.stops[origin] = workStopEntry{receipt: receipt, journalMark: mark}
		work.mu.Unlock()
		signalWork(WorkChangeStop)
		return receipt, latest.Invocation, nil
	}()
	if err != nil || receipt.StopID == "" {
		return receipt, latest, err
	}
	s.log.Info("conversation.work.operator_stop_recorded", "module", "conversation", "work_origin_id", origin, "stop_id", receipt.StopID,
		"latest_operation_id", receipt.LatestOperationID, "invocation_sequence", receipt.InvocationSequence)
	return receipt, latest, nil
}
