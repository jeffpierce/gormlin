package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A native turn leaves its provider session at the head it committed,
// whatever its outcome: completed, failed, stopped or interrupted. Codex keeps
// a stopped or failed turn in its thread and the next turn continues that
// thread, so the head carries the thread either way. That session is a
// "native_session" fact line in the conversation's transcript, prepared
// before the turn's result line. The exact head must be committed before a
// reader can use that prepared session. Native resume (the continuation
// snapshot), native tool catalog refresh and the native context checkpoints
// keyed by its receipt id read it back. A head committed by another route, or
// by a turn saved before these lines were written for every outcome, has
// none; the continuation snapshot then looks back to the newest earlier line
// (native_session_lookback.go).
const factNativeSession = "native_session"

// nativeSessionFact is what the completed native turn's receipt carried for
// the next turn: where the session lives (native home, binding, route model),
// which credential opened it, how the turn was continued, and the provider
// session itself.
type nativeSessionFact struct {
	Outcome               seam.Outcome                `json:"outcome,omitempty"`
	Error                 *seam.TypedError            `json:"error,omitempty"`
	HeadID                string                      `json:"head_id"`
	Generation            int64                       `json:"generation"`
	OperationID           string                      `json:"operation_id"`
	ReceiptID             string                      `json:"receipt_id"`
	Binding               seam.BindingCoordinate      `json:"actual_binding"`
	RouteModel            *seam.RouteModelCoordinate  `json:"actual_route_model,omitempty"`
	NativeHome            seam.NativeHomeAffinity     `json:"native_home,omitzero"`
	CredentialReferenceID *seam.CredentialReferenceID `json:"credential_reference_id,omitempty"`
	CredentialGeneration  *int64                      `json:"credential_generation,omitempty"`
	Continuation          *seam.ContinuationDecision  `json:"continuation,omitempty"`
	Session               seam.ProviderSession        `json:"provider_session"`
}

// completedNativeSession is the native session a native-agent commit leaves
// at head, whatever the turn's outcome, or nil when the turn is not a
// native-agent turn that reported a provider session. commitPairCore calls it
// before the result line is written, so a receipt that does not decode
// refuses the commit (the head does not advance) at its cause.
func completedNativeSession(req CommitRequest, head Head) (*nativeSessionFact, error) {
	switch seam.Outcome(req.Outcome) {
	case seam.OutcomeCompleted, seam.OutcomeFailed, seam.OutcomeCancelled, seam.OutcomeInterrupted:
	default:
		return nil, nil
	}
	if len(req.Receipt) == 0 {
		return nil, nil
	}
	var rec seam.Receipt
	if err := json.Unmarshal(req.Receipt, &rec); err != nil {
		return nil, fmt.Errorf("conversation: decode %s receipt %s of operation %s: %w", req.Outcome, req.ReceiptID, req.OperationID, err)
	}
	if rec.ActualBinding == nil || rec.ActualBinding.ExecutionMode != seam.ExecutionModeNativeAgent {
		return nil, nil
	}
	if req.Outcome != string(seam.OutcomeCompleted) && (string(rec.Outcome) != req.Outcome || string(rec.OperationID) != req.OperationID || string(rec.ReceiptID) != req.ReceiptID) {
		slog.Default().Warn("conversation.native_session.not_recorded", "module", string(seam.ModuleConversation),
			"conversation_id", req.ConversationID, "operation_id", req.OperationID, "head_id", head.HeadID,
			"generation", head.Generation, "outcome", req.Outcome, "receipt_outcome", rec.Outcome,
			"receipt_operation_id", rec.OperationID, "receipt_id", rec.ReceiptID, "cause_type", "receipt_names_another_operation",
			"effect", "the head keeps no Codex thread of its own; the next turn continues the newest earlier thread line")
		return nil, nil
	}
	if rec.ProviderSession == nil || rec.ProviderSession.ProviderSessionID == "" {
		slog.Default().Debug("conversation.native_session.none", "module", string(seam.ModuleConversation),
			"conversation_id", req.ConversationID, "operation_id", req.OperationID, "head_id", head.HeadID,
			"generation", head.Generation, "outcome", req.Outcome, "reason", "provider_session_missing",
			"decision", "the next native turn continues the newest earlier thread line")
		return nil, nil
	}
	return &nativeSessionFact{HeadID: head.HeadID, Generation: head.Generation, OperationID: req.OperationID,
		ReceiptID: string(rec.ReceiptID), Binding: *rec.ActualBinding, RouteModel: seam.CloneRouteModelCoordinate(rec.ActualRouteModel),
		NativeHome: rec.NativeHome, CredentialReferenceID: rec.CredentialReferenceID, CredentialGeneration: rec.CredentialGeneration,
		Continuation: rec.Continuation, Session: *rec.ProviderSession, Outcome: rec.Outcome, Error: rec.Error}, nil
}

// appendNativeSession writes the head's native session line (nothing when the
// turn left none).
func appendNativeSession(ctx context.Context, files *TranscriptFiles, conversationID string, fact *nativeSessionFact) error {
	if fact == nil {
		return nil
	}
	if err := files.AppendFact(ctx, conversationID, factNativeSession, fact); err != nil {
		return fmt.Errorf("conversation: write native session of head %s: %w", fact.HeadID, err)
	}
	slog.Default().Debug("conversation.native_session.recorded", "module", string(seam.ModuleConversation),
		"conversation_id", conversationID, "operation_id", fact.OperationID, "head_id", fact.HeadID,
		"generation", fact.Generation, "receipt_id", fact.ReceiptID, "outcome", fact.Outcome,
		"provider_session_id", fact.Session.ProviderSessionID, "provider_turn_id", fact.Session.ProviderTurnID)
	return nil
}

// continuationReceipt is the head's native session in the shape the
// continuation snapshot and its policy read (seam.ContinuationSnapshot still
// names it Receipt): only the fields the native session line carries.
func (f nativeSessionFact) continuationReceipt(conversationID string) *seam.Receipt {
	binding, session := f.Binding, f.Session
	outcome := f.Outcome
	if outcome == "" { // Existing completed facts predate explicit outcome.
		outcome = seam.OutcomeCompleted
	}
	return &seam.Receipt{
		Envelope:  seam.Envelope{OperationID: seam.OpaqueID(f.OperationID), Causal: seam.Causal{ConversationID: seam.OpaqueID(conversationID)}},
		ReceiptID: seam.OpaqueID(f.ReceiptID), Outcome: outcome, Error: f.Error, ActualBinding: &binding,
		ActualRouteModel: seam.CloneRouteModelCoordinate(f.RouteModel), NativeHome: f.NativeHome,
		CredentialReferenceID: f.CredentialReferenceID, CredentialGeneration: f.CredentialGeneration,
		Continuation: f.Continuation, ProviderSession: &session,
	}
}
