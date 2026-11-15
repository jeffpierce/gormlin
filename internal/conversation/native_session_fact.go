package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A completed native turn or qualified Codex context-overflow turn leaves its provider session at the head it
// committed. That session is a "native_session" fact line in the
// conversation's transcript, prepared before the turn's result line. The
// exact head must be committed before a reader can use that prepared session.
// Native resume (the continuation snapshot), native tool catalog refresh and
// the native context checkpoints keyed by its receipt id read it back from
// the head's lines. The last native_session line wins, and it belongs only to
// the head it names: a head committed by any other stopped (partial) turn, by another
// route, or in a transcript written before these lines existed has none, so
// the next native turn starts a fresh native session that imports the
// committed history.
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

// completedNativeSession is the native session a completed or qualified overflow commit leaves at
// head, or nil when the turn is not an eligible native-agent turn that
// reported a provider session. commitPairCore calls it before the result line
// is written, so a receipt that does not decode refuses the commit (the head
// does not advance) at its cause.
func completedNativeSession(req CommitRequest, head Head) (*nativeSessionFact, error) {
	if (req.Outcome != string(seam.OutcomeCompleted) && req.Outcome != string(seam.OutcomeFailed)) || len(req.Receipt) == 0 {
		return nil, nil
	}
	var rec seam.Receipt
	if err := json.Unmarshal(req.Receipt, &rec); err != nil {
		return nil, fmt.Errorf("conversation: decode completed receipt %s of operation %s: %w", req.ReceiptID, req.OperationID, err)
	}
	if req.Outcome != string(seam.OutcomeCompleted) && !seam.NativeOverflowContinuation(&rec) {
		return nil, nil
	}
	if req.Outcome == string(seam.OutcomeFailed) && (string(rec.Outcome) != req.Outcome || string(rec.OperationID) != req.OperationID || string(rec.ReceiptID) != req.ReceiptID) {
		return nil, fmt.Errorf("conversation: native session receipt does not match its committed operation")
	}
	if rec.ActualBinding == nil || rec.ActualBinding.ExecutionMode != seam.ExecutionModeNativeAgent {
		return nil, nil
	}
	if rec.ProviderSession == nil || rec.ProviderSession.ProviderSessionID == "" {
		slog.Default().Debug("conversation.native_session.none", "module", string(seam.ModuleConversation),
			"conversation_id", req.ConversationID, "operation_id", req.OperationID, "head_id", head.HeadID,
			"generation", head.Generation, "reason", "provider_session_missing",
			"decision", "next native turn starts a fresh native session")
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
		"generation", fact.Generation, "receipt_id", fact.ReceiptID,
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
