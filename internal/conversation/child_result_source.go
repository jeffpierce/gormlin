package conversation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/childreport"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	childSourceAdmission       = "admission_decision"
	childSourceProvider        = "provider_result"
	childSourceConversation    = "conversation_result"
	childSourceRecovery        = "recovered_completion"
	childSourceRetire          = "recovery_retirement"
	childSourceStop            = "unadmitted_stop"
	childSourceOperatorStop    = "operator_work_stop"
	childSourceNativeAbandon   = "native_local_abandon"
	childSourceOrdinaryAbandon = "ordinary_local_abandon"
)

type childOriginEvidence struct {
	Origin  dispatchOrigin
	Receipt seam.ChildAdmission
}

func (s *Store) childOriginEvidenceTx(ctx context.Context, q catalogReader, producer *WorkProducer, originID seam.OpaqueID) (childOriginEvidence, error) {
	return childOriginEvidenceForIdentityTx(ctx, q, producer.identity, originID)
}

func childOriginEvidenceForIdentityTx(ctx context.Context, q catalogReader, identity seam.WorkProducerIdentity, originID seam.OpaqueID) (childOriginEvidence, error) {
	origin, err := loadOriginForIdentityTx(ctx, q, identity, originID)
	if err != nil {
		return childOriginEvidence{}, err
	}
	if origin.kind != "child" {
		return childOriginEvidence{}, conversationMissing("child_work_origin_kind_mismatch")
	}
	key, err := producerKey(identity)
	if err != nil {
		return childOriginEvidence{}, err
	}
	var raw string
	if err = q.QueryRow(ctx, "SELECT result_json FROM work_origins WHERE work_origin_id=? AND producer_key=?", originID, key).Scan(&raw); err != nil {
		return childOriginEvidence{}, err
	}
	if len(raw) > maxJournalPayload {
		return childOriginEvidence{}, admissionProtocol("child_receipt_bounds", "The retained child admission exceeds its read bound.")
	}
	var receipt seam.ChildAdmission
	if err = json.Unmarshal([]byte(raw), &receipt); err != nil || receipt.SchemaVersion != seam.ChildAdmissionSchema || receipt.WorkOriginID != originID || receipt.Producer != identity || receipt.Child != origin.target || receipt.OperationID != origin.operationID {
		return childOriginEvidence{}, admissionProtocol("child_receipt_integrity", "The retained child admission is inconsistent.")
	}
	return childOriginEvidence{Origin: origin, Receipt: receipt}, nil
}

func validateChildResultSource(source seam.ChildResultSource) error {
	if source.Kind != childSourceAdmission && source.Kind != childSourceProvider && source.Kind != childSourceConversation && source.Kind != childSourceRecovery && source.Kind != childSourceRetire && source.Kind != childSourceStop && source.Kind != childSourceOperatorStop && source.Kind != childSourceNativeAbandon && source.Kind != childSourceOrdinaryAbandon {
		return admissionProtocol("child_result_source_kind", "The child result source kind is unsupported.")
	}
	if !boundedIdentity(string(source.OperationID), 512) || !boundedIdentity(string(source.ReceiptID), 512) {
		return admissionProtocol("child_result_source_identity", "The child result source identity is incomplete.")
	}
	switch source.Kind {
	case childSourceAdmission:
		if !boundedIdentity(string(source.DecisionCommandID), 512) || source.RecoveryEventID != "" {
			return admissionProtocol("child_result_source_coordinates", "The admission decision source coordinates are invalid.")
		}
	case childSourceProvider, childSourceConversation, childSourceStop, childSourceOperatorStop, childSourceNativeAbandon, childSourceOrdinaryAbandon:
		if source.DecisionCommandID != "" || source.RecoveryEventID != "" {
			return admissionProtocol("child_result_source_coordinates", "The provider result source has extra coordinates.")
		}
	case childSourceRecovery:
		if !boundedIdentity(string(source.RecoveryEventID), 512) || source.DecisionCommandID != "" {
			return admissionProtocol("child_result_source_coordinates", "The recovery source coordinates are invalid.")
		}
	case childSourceRetire:
		if !boundedIdentity(string(source.RecoveryEventID), 512) || source.DecisionCommandID != "" {
			return admissionProtocol("child_result_source_coordinates", "The recovery retirement source coordinates are invalid.")
		}
	}
	return nil
}

func childResultSourceDigest(observation seam.ChildResultObservation) (string, error) {
	observation.ResultID, observation.ReceiptID, observation.ResultSequence = "", "", 0
	observation.CreatedAt, observation.SourceDigest = time.Time{}, ""
	body, err := json.Marshal(observation)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]), nil
}

func resolveChildOutcomeTx(ctx context.Context, q catalogReader, producer *WorkProducer, originID seam.OpaqueID, source seam.ChildResultSource) (seam.ChildResultObservation, error) {
	var out seam.ChildResultObservation
	if err := validateChildResultSource(source); err != nil {
		return out, err
	}
	if producer == nil || originID == "" || !boundedIdentity(string(originID), 512) {
		return out, admissionProtocol("child_result_origin", "The child result origin identity is invalid.")
	}
	if producer.store == nil {
		return out, producerUnavailable("producer_store_missing")
	}
	evidence, err := producer.store.childOriginEvidenceTx(ctx, q, producer, originID)
	if err != nil {
		return out, err
	}
	out.SchemaVersion, out.ChildWorkOriginID = seam.ChildResultSchema, originID
	out.Producer, out.Child, out.Parent = producer.identity, evidence.Receipt.Child, evidence.Receipt.Destination
	out.Source = source
	switch source.Kind {
	case childSourceAdmission:
		err = resolveAdmissionDecisionTx(ctx, q, producer, evidence, &out)
	case childSourceProvider:
		err = resolveProviderResultTx(ctx, q, producer, evidence, &out)
	case childSourceConversation:
		err = resolveConversationResultTx(ctx, q, producer, evidence, &out)
	case childSourceRecovery:
		err = resolveRecoveredCompletionTx(ctx, q, producer, evidence, &out)
	case childSourceRetire:
		err = resolveRecoveryRetirementTx(ctx, q, producer, evidence, &out)
	case childSourceNativeAbandon:
		err = resolveNativeAbandonChildTx(ctx, q, producer, evidence, &out)
	case childSourceOrdinaryAbandon:
		err = resolveOrdinaryOrphanReleaseChildTx(ctx, q, producer, evidence, &out)
	case childSourceStop:
		err = resolveChildStopTx(ctx, q, producer, &out)
	case childSourceOperatorStop:
		err = resolveOperatorWorkStopTx(ctx, q, producer, &out)
	}
	if err != nil {
		return seam.ChildResultObservation{}, err
	}
	digest, err := childResultSourceDigest(out)
	if err != nil {
		return seam.ChildResultObservation{}, err
	}
	out.SourceDigest = digest
	encoded, err := json.Marshal(out)
	if err != nil || len(encoded) > 16<<20 {
		return seam.ChildResultObservation{}, admissionProtocol("child_result_bounds", "The child result observation exceeds its read bound.")
	}
	return out, nil
}

func resolveAdmissionDecisionTx(ctx context.Context, q catalogReader, producer *WorkProducer, evidence childOriginEvidence, out *seam.ChildResultObservation) error {
	key, err := producerKey(producer.identity)
	if err != nil {
		return err
	}
	d, err := readWorkDecisionTx(ctx, q, key, out.ChildWorkOriginID, out.Source.DecisionCommandID)
	if err != nil {
		return err
	}
	if d.Decision.WorkOriginID != out.ChildWorkOriginID || d.Decision.Command.WorkOriginID != out.ChildWorkOriginID || d.Decision.Observation.OperationID != out.Source.OperationID || d.Decision.ReceiptID != out.Source.ReceiptID {
		return admissionProtocol("child_result_decision_association", "The admission decision does not belong to this child result source.")
	}
	if err = validateDecisionObservation(d.Decision.Command, evidence.Origin.operationID, d.Decision.Observation, d.Decision.Outcome); err != nil {
		return err
	}
	out.DecisionID, out.Outcome, out.Error, out.Hold = d.Decision.DecisionID, d.Decision.Outcome, d.Decision.Observation.Error, d.Decision.Observation.Hold
	out.SourceObservedAt = d.Decision.CreatedAt
	if out.SourceObservedAt.IsZero() || !validChildOutcome(out.Outcome) {
		return admissionProtocol("child_result_decision_outcome", "The admission decision outcome is incomplete.")
	}
	return nil
}

func resolveProviderResultTx(ctx context.Context, q catalogReader, producer *WorkProducer, evidence childOriginEvidence, out *seam.ChildResultObservation) error {
	stored, err := readChildSourceInvocationTx(ctx, q, producer, evidence, out.Source)
	if err != nil {
		return err
	}
	if err = readOriginalWorkResultTx(ctx, q, &stored, producer.store.transcriptFiles); err != nil {
		return err
	}
	if stored.Invocation.Result == nil || stored.Invocation.Result.ReceiptID != out.Source.ReceiptID {
		return conversationMissing("child_result_provider_result_missing")
	}
	result := stored.Invocation.Result
	out.InvocationID, out.OriginalOperationID = stored.Invocation.InvocationID, result.OperationID
	out.Outcome, out.Response, out.Error = result.Outcome, result.Response, result.Error
	report := result.FinalAssistantReport
	if report == nil && result.ActualBinding != nil && result.ActualBinding.ExecutionMode == seam.ExecutionModeNativeAgent {
		// A native result without a qualified final phase must not fall back to
		// commentary or text ordering.
		report = &seam.AssistantReportReference{Kind: seam.AssistantReportUnavailable}
	}
	out.FinalAssistantReport = cloneAssistantReportReference(report)
	if report != nil {
		out.FinalAssistantContent, err = childreport.AssistantReportContent(result)
		if err != nil {
			return admissionProtocol("child_result_report_reference", "The canonical child final-report reference does not resolve to retained content.")
		}
	}
	var receiptJSON string
	if err = q.QueryRow(ctx, "SELECT receipt_json FROM receipts WHERE receipt_id=? AND operation_id=?", result.ReceiptID, result.OperationID).Scan(&receiptJSON); err != nil {
		return err
	}
	var receipt seam.Receipt
	if err = json.Unmarshal([]byte(receiptJSON), &receipt); err != nil {
		return admissionProtocol("child_result_provider_receipt_json", "The retained provider receipt is not valid JSON.")
	}
	if receipt.ReceiptID != result.ReceiptID {
		return admissionProtocol("child_result_provider_receipt_id", "The retained provider receipt_id does not match the result receipt_id.")
	}
	if receipt.OperationID != result.OperationID {
		return admissionProtocol("child_result_provider_operation_id", "The retained provider operation_id does not match the result operation_id.")
	}
	if receipt.Outcome != result.Outcome {
		return admissionProtocol("child_result_provider_outcome_mismatch", "The retained provider receipt outcome does not match the result outcome.")
	}
	if receipt.Timing.TerminalAt != nil {
		out.SourceObservedAt = *receipt.Timing.TerminalAt
	} else {
		out.SourceObservedAt = receipt.Envelope.CreatedAt
	}
	if out.SourceObservedAt.IsZero() || !validChildOutcome(out.Outcome) {
		return admissionProtocol("child_result_provider_outcome", "The provider result outcome is incomplete.")
	}
	return nil
}

func validChildOutcome(outcome seam.Outcome) bool {
	switch outcome {
	case seam.OutcomeCompleted, seam.OutcomeFailed, seam.OutcomeCancelled, seam.OutcomeHeld, seam.OutcomeUncertain:
		return true
	default:
		return false
	}
}
