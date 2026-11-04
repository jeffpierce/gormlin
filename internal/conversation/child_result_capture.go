package conversation

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func validateChildResultCaptureCommand(cmd seam.ChildResultCaptureCommand) error {
	for _, id := range []seam.OpaqueID{cmd.CommandID, cmd.ChildWorkOriginID, cmd.Source.OperationID, cmd.Source.ReceiptID, cmd.Source.DecisionCommandID, cmd.Source.RecoveryEventID} {
		if id != "" && !boundedIdentity(string(id), 512) {
			return admissionProtocol("capture_identity", "The child result capture identity is invalid.")
		}
	}
	if cmd.CommandID == "" || cmd.ChildWorkOriginID == "" || cmd.ProducerRevision <= 0 || cmd.Source.Kind == "" || cmd.Source.OperationID == "" || cmd.Source.ReceiptID == "" {
		return admissionProtocol("capture_shape", "The child result capture command is incomplete.")
	}
	switch cmd.Source.Kind {
	case "admission_decision":
		if cmd.Source.DecisionCommandID == "" || cmd.Source.RecoveryEventID != "" {
			return admissionProtocol("capture_source", "The admission decision source coordinates are invalid.")
		}
	case "provider_result", "conversation_result", "unadmitted_stop", "operator_work_stop", "native_local_abandon", "ordinary_local_abandon", childSourceRestart:
		if cmd.Source.DecisionCommandID != "" || cmd.Source.RecoveryEventID != "" {
			return admissionProtocol("capture_source", "The provider result source coordinates are invalid.")
		}
	case "recovered_completion", "recovery_retirement":
		if cmd.Source.RecoveryEventID == "" || cmd.Source.DecisionCommandID != "" {
			return admissionProtocol("capture_source", "The recovery source coordinates are invalid.")
		}
	default:
		return admissionProtocol("capture_source", "The child result source kind is invalid.")
	}
	return nil
}

// checkChildResultCommandCollision accepts every command id: command ids are not remembered, so
// there is nothing to collide with.
func checkChildResultCommandCollision(_ context.Context, _ seam.OpaqueID) error {
	return nil
}

func (s *Store) CaptureChildResult(ctx context.Context, producer *WorkProducer, command seam.ChildResultCaptureCommand) (seam.ChildResultObservation, error) {
	out, err := s.captureChildResult(ctx, producer, command)
	if err == nil || s == nil {
		return out, err
	}
	if isPermanentChildCaptureRefusal(err) {
		refusal, settledNow, settleErr := s.settleChildResultCaptureRefusal(ctx, producer, command, err)
		if settleErr == nil {
			if settledNow && s.log != nil {
				s.log.Info("conversation.child.result_capture_refused", "module", "conversation", "receipt", true, "effect", "the child's result is settled as refused and no parent wake is published", "command_id", safeLogID(command.CommandID),
					"child_origin_id", safeLogID(command.ChildWorkOriginID), "operation_id", safeLogID(command.Source.OperationID),
					"source_kind", command.Source.Kind, "source_receipt_id", safeLogID(command.Source.ReceiptID), "code", admissionErrorCode(err),
					"cause_type", refusal.CauseType, "cause", refusal.Cause)
			}
			return out, seam.ChildResultCaptureSettledError{RefusalID: refusal.RefusalID, Cause: err}
		}
		err = errors.Join(err, settleErr)
	}
	if s.log != nil {
		code, causeType, cause := childCaptureRefusalCause(err)
		refusalLog(s.log, err, "conversation.child.result_capture_refused", "module", "conversation", "command_id", safeLogID(command.CommandID),
			"child_origin_id", safeLogID(command.ChildWorkOriginID), "operation_id", safeLogID(command.Source.OperationID),
			"source_kind", command.Source.Kind, "source_receipt_id", safeLogID(command.Source.ReceiptID), "code", code, "cause_type", causeType, "cause", cause)
	}
	return out, err
}

func (s *Store) captureChildResult(ctx context.Context, producer *WorkProducer, command seam.ChildResultCaptureCommand) (seam.ChildResultObservation, error) {
	var empty seam.ChildResultObservation
	if producer == nil {
		return empty, producerUnavailable("producer_capability_invalid")
	}
	if err := producer.validFor(s); err != nil {
		return empty, err
	}
	if err := validateChildResultCaptureCommand(command); err != nil {
		return empty, err
	}
	st, err := s.children()
	if err != nil {
		return empty, err
	}
	if existing, ok := st.resultForSource(command.ChildWorkOriginID, command.Source); ok {
		s.log.Info("conversation.child.result_capture_deduplicated", "module", "conversation", "command_id", command.CommandID, "result_id", existing.ResultID, "source_receipt_id", existing.Source.ReceiptID)
		return existing, nil
	}
	if err = producer.validator(ctx, producer.identity, command.ProducerRevision); err != nil {
		return empty, typedAdmissionError(err, seam.CodeRouteUnavailable, seam.PhaseRouting, "producer_resource_refused", "The child result producer is unavailable.")
	}
	obs, err := resolveChildOutcome(ctx, producer, command.ChildWorkOriginID, command.Source)
	if err != nil {
		return empty, err
	}
	if err = producer.validFor(s); err != nil {
		return empty, err
	}
	obs.CloseoutRolloverCommandID = closeoutRolloverFor(obs)
	st.mu.Lock()
	if existing, ok := st.resultForSourceLocked(command.ChildWorkOriginID, command.Source); ok {
		st.mu.Unlock()
		return existing, nil
	}
	st.resultSeq++
	obs.SchemaVersion = seam.ChildResultSchema
	obs.ResultID = seam.NewOpaqueID()
	obs.ReceiptID = seam.NewOpaqueID()
	obs.ResultSequence = st.resultSeq
	obs.Producer = producer.identity
	obs.CreatedAt = time.Now().UTC()
	st.results[obs.ResultID] = obs
	st.mu.Unlock()
	if err = s.recordChildResultDurable(obs); err != nil {
		s.log.Error("conversation.child.result_record_failed", "module", "conversation", "result_id", obs.ResultID, "child_origin_id", obs.ChildWorkOriginID, "cause", err.Error())
		st.mu.Lock()
		delete(st.results, obs.ResultID)
		st.mu.Unlock()
		return empty, err
	}
	s.settleChildJob(obs.ChildWorkOriginID, jobStateForOutcome(obs.Outcome), "")
	s.log.Info("conversation.child.result_captured", "module", "conversation", "command_id", command.CommandID, "result_id", obs.ResultID, "receipt_id", obs.ReceiptID, "result_sequence", obs.ResultSequence, "child_origin_id", obs.ChildWorkOriginID, "source_kind", obs.Source.Kind, "source_operation_id", obs.Source.OperationID, "source_receipt_id", obs.Source.ReceiptID, "outcome", obs.Outcome)
	return obs, nil
}

func (st *childState) resultForSource(origin seam.OpaqueID, source seam.ChildResultSource) (seam.ChildResultObservation, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.resultForSourceLocked(origin, source)
}

func (st *childState) resultForSourceLocked(origin seam.OpaqueID, source seam.ChildResultSource) (seam.ChildResultObservation, bool) {
	for _, r := range st.results {
		if r.ChildWorkOriginID == origin && r.Source.Kind == source.Kind && r.Source.ReceiptID == source.ReceiptID {
			return r, true
		}
	}
	return seam.ChildResultObservation{}, false
}
