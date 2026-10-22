package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"reflect"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// readNativeAbandonActionTx is the reusable historical action reader. It is
// keyed by the immutable source operation and action receipt, and never asks
// a provider or opens credentials. Callers decide separately whether the
// saved head is still the current continuation head.
func readNativeAbandonActionTx(ctx context.Context, q catalogReader, sourceOperationID, receiptID seam.OpaqueID) (seam.NativeOrphanReleaseReply, error) {
	var out seam.NativeOrphanReleaseReply
	var raw, actionOperationID, actionCommandID, actionConversationID, actionCreatedAt, actionEndpointID, actionDigestValue, source, prior, fresh string
	err := q.QueryRow(ctx, `SELECT a.result_json,a.operation_id,a.command_id,a.conversation_id,a.created_at,a.endpoint_id,a.request_digest,r.source_operation_id,r.prior_observation_id,r.fresh_observation_id
		FROM conversation_actions a JOIN orphan_releases r ON r.command_id=a.command_id
		WHERE a.action=? AND a.receipt_id=? AND r.source_operation_id=?`, nativeOrphanAction, string(receiptID), string(sourceOperationID)).Scan(&raw, &actionOperationID, &actionCommandID, &actionConversationID, &actionCreatedAt, &actionEndpointID, &actionDigestValue, &source, &prior, &fresh)
	if errorsIsNoRows(err) {
		return out, orphanHeld("native_abandon_receipt_missing", "The retained native abandonment action is unavailable.")
	}
	if err != nil {
		return out, err
	}
	if len(raw) > maxJournalPayload || json.Unmarshal([]byte(raw), &out) != nil {
		return out, orphanHeld("native_abandon_receipt_invalid", "The retained native abandonment receipt is invalid.")
	}
	base := out.OrphanReleaseReply
	ctxValue := out.Context
	conversationID := base.ConversationID
	if source != string(sourceOperationID) || actionCreatedAt == "" || base.OperationID != sourceOperationID || base.ConversationID == "" || actionConversationID != string(base.ConversationID) || base.HeadID == "" || base.Generation < 0 || base.ReceiptID != receiptID || base.Outcome != "abandoned_unknown" || base.RemoteOutcome != "unknown" || base.CreatedAt.IsZero() || actionOperationID != string(base.ActionOperationID) || actionCommandID != string(base.CommandID) || base.ActionOperationID == "" || base.CommandID == "" || ctxValue.ReceiptID != receiptID || ctxValue.OperationID != sourceOperationID || ctxValue.ConversationID != conversationID || ctxValue.HeadID != base.HeadID || ctxValue.Generation != base.Generation || ctxValue.Authority.OperationID != sourceOperationID || ctxValue.Authority.NativeHome.Validate() != nil || ctxValue.Authority.CredentialReferenceID == "" || ctxValue.Authority.CredentialGeneration <= 0 || ctxValue.CredentialSource == "" {
		return out, orphanHeld("native_abandon_context_mismatch", "The retained native abandonment action has inconsistent immutable identity.")
	}
	actionTime, timeErr := time.Parse(time.RFC3339Nano, actionCreatedAt)
	if timeErr != nil || !actionTime.Equal(base.CreatedAt) {
		return out, orphanHeld("native_abandon_time_mismatch", "The action timestamp does not match its retained receipt.")
	}
	owner, identity, command, err := validateNativeAbandonOriginalTx(ctx, q, base, ctxValue)
	if err != nil {
		return out, err
	}
	if prior == "" || fresh == "" || prior == fresh {
		return out, orphanHeld("native_abandon_observations_missing", "The native abandonment receipt does not retain both exact host observations.")
	}
	request, err := readNativeAbandonRequestTx(ctx, q, prior, base)
	if err != nil {
		return out, err
	}
	if string(request.Endpoint.EndpointID) != actionEndpointID || request.Endpoint.PrincipalID != owner.PrincipalID {
		return out, orphanHeld("native_abandon_actor_mismatch", "The recovery actor does not match the saved action and original principal.")
	}
	release := seam.OrphanReleaseCommand{OrphanInspectRequest: request, CommandID: base.CommandID, ObservationID: seam.OpaqueID(prior), AcknowledgeUncertainty: true}
	if out.Recovery != nil {
		endpoint, recoveryErr := validateWorkerRecoveryInvocationRead(ctx, q, *out.Recovery, false)
		if recoveryErr != nil {
			return out, recoveryErr
		}
		if endpoint != request.Endpoint || base.CommandID != seam.WorkerRecoveryCommandID(*out.Recovery) {
			return out, recoveryAuthError("worker_recovery_receipt_identity", "The retained abandonment command or endpoint differs from its accepted recovery actor.")
		}
		if err = validateRecoveryActionArguments(*out.Recovery, "abandon_native", base.OperationID, base.HeadID, seam.OpaqueID(prior), base.Generation, true); err != nil {
			return out, err
		}
		release.Recovery = out.Recovery
	}
	expectedDigest, err := nativeOrphanActionDigest(release)
	if err != nil {
		return out, err
	}
	if expectedDigest != actionDigestValue {
		return out, orphanHeld("native_abandon_request_mismatch", "The saved recovery request differs from its immutable action digest.")
	}
	if err = validateNativeAbandonObservation(ctx, q, prior, request, owner, identity, "native_inspection", base.CreatedAt); err != nil {
		return out, err
	}
	if err = validateNativeAbandonObservation(ctx, q, fresh, request, owner, identity, "native_recheck", base.CreatedAt); err != nil {
		return out, err
	}
	var framePayload string
	if err := q.QueryRow(ctx, `SELECT payload_json FROM conversation_frames WHERE conversation_id=? AND operation_id=? AND schema_version=? AND event_key=?`, string(conversationID), string(sourceOperationID), seam.SchemaNativeOrphanAbandoned, nativeOrphanAction+":"+string(receiptID)).Scan(&framePayload); err != nil {
		return out, orphanHeld("native_abandon_frame_missing", "The retained native abandonment frame is unavailable.")
	}
	if framePayload != raw {
		return out, orphanHeld("native_abandon_frame_mismatch", "The retained native abandonment frame differs from its action receipt.")
	}
	var dispatchState, expectedHead string
	var active bool
	var expectedGeneration int
	if err := q.QueryRow(ctx, `SELECT state,active,expected_head_id,expected_generation FROM dispatch_intents WHERE operation_id=?`, string(sourceOperationID)).Scan(&dispatchState, &active, &expectedHead, &expectedGeneration); err != nil {
		return out, err
	}
	if active || dispatchState != "abandoned_unknown" || expectedHead != string(base.HeadID) || expectedGeneration != base.Generation {
		return out, orphanHeld("native_abandon_dispatch_mismatch", "The retained native dispatch is not durably abandoned at its accepted head.")
	}
	var attemptState, acceptedHead, decisionRaw, commandRaw, authorityRaw string
	if err := q.QueryRow(ctx, `SELECT state,accepted_head,decision_json,command_json,authority_json FROM provider_attempts WHERE operation_id=? AND conversation_id=?`, string(sourceOperationID), string(conversationID)).Scan(&attemptState, &acceptedHead, &decisionRaw, &commandRaw, &authorityRaw); err != nil {
		return out, err
	}
	var decision seam.ContinuationDecision
	var savedCommand seam.SendCommand
	var authority seam.AttemptAuthority
	if len(decisionRaw) > maxJournalPayload || len(commandRaw) > maxJournalPayload || len(authorityRaw) > maxJournalPayload || json.Unmarshal([]byte(decisionRaw), &decision) != nil || json.Unmarshal([]byte(commandRaw), &savedCommand) != nil || json.Unmarshal([]byte(authorityRaw), &authority) != nil || attemptState != "abandoned_unknown" || acceptedHead != string(base.HeadID) || !reflect.DeepEqual(savedCommand, command) || !reflect.DeepEqual(authority, ctxValue.Authority) || decision.NativeHome != authority.NativeHome || decision.CredentialSource != ctxValue.CredentialSource {
		return out, orphanHeld("native_abandon_attempt_mismatch", "The retained native provider attempt no longer matches its abandonment action.")
	}
	return out, nil
}

func readNativeAbandonContext(ctx context.Context, q catalogReader, conversationID, headID string, generation int) (*seam.NativeAbandonContext, error) {
	var raw, source string
	err := q.QueryRow(ctx, `SELECT a.result_json,r.source_operation_id FROM conversation_actions a JOIN orphan_releases r ON r.command_id=a.command_id WHERE a.action=? AND a.conversation_id=? ORDER BY a.created_at DESC, a.command_id DESC LIMIT 1`, nativeOrphanAction, string(conversationID)).Scan(&raw, &source)
	if errorsIsNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var reply seam.NativeOrphanReleaseReply
	if json.Unmarshal([]byte(raw), &reply) != nil {
		return nil, orphanHeld("native_abandon_receipt_invalid", "The retained native abandonment receipt is invalid.")
	}
	reply, err = readNativeAbandonActionTx(ctx, q, seam.OpaqueID(source), reply.ReceiptID)
	if err != nil {
		return nil, err
	}
	ctxValue := reply.Context
	if ctxValue.ConversationID != seam.OpaqueID(conversationID) {
		return nil, orphanHeld("native_abandon_context_mismatch", "The retained native abandonment context belongs to another conversation.")
	}
	if ctxValue.HeadID != seam.OpaqueID(headID) || ctxValue.Generation != generation {
		return nil, nil
	}
	return &ctxValue, nil
}

func errorsIsNoRows(err error) bool { return err == sql.ErrNoRows }
