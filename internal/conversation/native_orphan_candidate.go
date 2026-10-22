package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// qualifyNativeOrphanTx validates only immutable local coordinates. It never
// opens a credential or provider and never treats a session row as terminal.
func qualifyNativeOrphanTx(ctx context.Context, q catalogReader, req seam.OrphanInspectRequest, accepted seam.Accepted, command seam.SendCommand, binding seam.BindingCoordinate, mode seam.ExecutionMode, out *orphanCandidate) error {
	if mode != seam.ExecutionModeNativeAgent || binding.ExecutionMode != seam.ExecutionModeNativeAgent {
		return orphanHeld("native_candidate_required", "The retained request is not a qualified managed-native attempt.")
	}
	var acceptedHead, state, decisionRaw, sessionRaw, commandRaw string
	var authorityRaw sql.NullString
	err := q.QueryRow(ctx, `SELECT accepted_head,decision_json,session_json,state,command_json,authority_json FROM provider_attempts WHERE operation_id=? AND conversation_id=?`, string(req.OperationID), string(req.ConversationID)).Scan(&acceptedHead, &decisionRaw, &sessionRaw, &state, &commandRaw, &authorityRaw)
	if err == sql.ErrNoRows {
		return orphanHeld("native_attempt_missing", "The retained native provider attempt is unavailable.")
	}
	if err != nil {
		return err
	}
	if acceptedHead != string(req.ExpectedHeadID) || state != "pending" {
		return orphanHeld("native_attempt_not_pending", "The retained native attempt is no longer pending at this conversation head.")
	}
	var decision seam.ContinuationDecision
	var session seam.ProviderSession
	var savedCommand seam.SendCommand
	if json.Unmarshal([]byte(decisionRaw), &decision) != nil || json.Unmarshal([]byte(sessionRaw), &session) != nil || json.Unmarshal([]byte(commandRaw), &savedCommand) != nil {
		return orphanHeld("native_attempt_metadata_invalid", "The retained native attempt metadata is invalid.")
	}
	if !authorityRaw.Valid || authorityRaw.String == "" {
		return orphanHeld("native_authority_missing", "The retained native attempt has no immutable authority coordinates.")
	}
	var authority seam.AttemptAuthority
	if json.Unmarshal([]byte(authorityRaw.String), &authority) != nil {
		return orphanHeld("native_authority_invalid", "The retained native authority coordinates are invalid.")
	}
	if savedCommand.CommandID != command.CommandID || savedCommand.ConversationID != command.ConversationID || savedCommand.ConversationHeadID != command.ConversationHeadID || savedCommand.ExpectedConversationGeneration != command.ExpectedConversationGeneration || savedCommand.MessageID != command.MessageID || savedCommand.MessageGeneration != command.MessageGeneration || savedCommand.ModelBindingID != command.ModelBindingID || savedCommand.ExecutionMode != command.ExecutionMode || !sameSendRouteIntent(savedCommand.RouteModel, command.RouteModel) || !sameRouteModelIdentity(authority.RouteModel, accepted.SelectedRouteModel) || authority.OperationID != req.OperationID || authority.TraceID != accepted.TraceID || authority.ReceiptID != accepted.ReceiptID || authority.Binding != binding || authority.Binding.AccountID != authority.NativeHome.AccountID || authority.NativeHome.Validate() != nil || authority.CredentialReferenceID == "" || authority.CredentialGeneration <= 0 || decision.NativeHome != authority.NativeHome || decision.CredentialSource == "" || (session.ProviderSessionID == "" && session.ProviderTurnID != "") {
		return orphanHeld("native_authority_mismatch", "The retained native authority does not match the accepted attempt.")
	}
	*out = func() orphanCandidate {
		copy := *out
		copy.nativeValid = true
		copy.authority = &authority
		copy.decision = decision
		copy.session = session
		return copy
	}()
	return nil
}

func sameOrphanCandidate(a, b orphanCandidate) bool { return reflect.DeepEqual(a, b) }
