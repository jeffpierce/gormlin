package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const nativeOrphanAction = "native-orphan-abandon"

func (s *Store) AbandonNativeOrphan(ctx context.Context, cmd seam.OrphanReleaseCommand) (reply seam.NativeOrphanReleaseReply, err error) {
	if !boundedIdentity(string(cmd.CommandID), 512) {
		return reply, orphanHeld("command_missing", "A native abandonment command identity is required.")
	}
	if cmd.Recovery != nil {
		if err := validateNativeRecoveryAbandonCommand(ctx, s, cmd); err != nil {
			return reply, err
		}
	}
	digest, err := nativeOrphanActionDigest(cmd)
	if err != nil {
		return reply, err
	}
	rtx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return reply, err
	}
	prior, found, err := priorNativeOrphanTx(ctx, rtx, cmd.CommandID, digest)
	rtx.Close()
	if err != nil || found {
		return prior, err
	}
	if !cmd.AcknowledgeUncertainty {
		return reply, orphanHeld("uncertainty_not_acknowledged", "Acknowledge that the native remote result and external effects remain unknown.")
	}
	c, err := s.readOrphan(ctx, cmd.OrphanInspectRequest)
	if err != nil {
		return reply, err
	}
	if !c.native || !c.nativeValid || c.authority == nil {
		return reply, orphanHeld("native_candidate_invalid", "The retained request is not a qualified native abandonment candidate.")
	}
	rtx, err = s.ledger.BeginRead(ctx)
	if err != nil {
		return reply, err
	}
	err = matchingNativeDeadObservationTx(ctx, rtx, cmd, c)
	rtx.Close()
	if err != nil {
		return reply, err
	}
	fresh := s.observeOwner(ctx, c)
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return reply, err
	}
	defer tx.Rollback()
	if prior, found, err = priorNativeOrphanTx(ctx, tx, cmd.CommandID, digest); err != nil || found {
		return prior, err
	}
	current, err := loadOrphanTx(ctx, tx, cmd.OrphanInspectRequest)
	if err != nil {
		return reply, err
	}
	if !sameOrphanCandidate(current, c) {
		return reply, orphanHeld("owner_changed", "The retained native owner changed before abandonment.")
	}
	if cmd.Recovery != nil {
		if _, err = s.ValidateWorkerRecoveryInvocationTx(ctx, tx, *cmd.Recovery, true); err != nil {
			return reply, err
		}
		if _, _, err = validateRecoverySourcePrincipal(ctx, tx, cmd.Recovery.Actor, cmd.OperationID); err != nil {
			return reply, err
		}
	}
	if err = matchingNativeDeadObservationTx(ctx, tx, cmd, c); err != nil {
		return reply, err
	}
	freshView, err := saveOrphanObservationTx(ctx, tx, cmd.OrphanInspectRequest, c, fresh, "native_recheck")
	if err != nil {
		return reply, err
	}
	if fresh.State != "dead" {
		if err = tx.Commit(); err != nil {
			return reply, err
		}
		return reply, orphanHeld("fresh_owner_not_dead", "The original host is running or cannot be verified; the native request remains held.")
	}
	var used int
	if err = tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM operations WHERE command_id=?) + (SELECT count(*) FROM dispatch_intents WHERE command_id=?) + (SELECT count(*) FROM conversation_actions WHERE command_id=?)`, cmd.CommandID, cmd.CommandID, cmd.CommandID).Scan(&used); err != nil {
		return reply, err
	}
	if used != 0 {
		return reply, catalogError(seam.CodeConversationActionConflict, "command_used_by_operation", "This command identity already belongs to another accepted operation.")
	}
	now := time.Now().UTC()
	base := seam.OrphanReleaseReply{CommandID: cmd.CommandID, ReceiptID: seam.NewOpaqueID(), ActionOperationID: seam.NewOpaqueID(), OperationID: cmd.OperationID, ConversationID: cmd.ConversationID, HeadID: cmd.ExpectedHeadID, Generation: cmd.ExpectedGeneration, Outcome: "abandoned_unknown", RemoteOutcome: "unknown", CreatedAt: now, Message: "The local native owner is abandoned. The remote result and external effects remain unknown; the next explicit native message starts a fresh context from committed history."}
	reply = seam.NativeOrphanReleaseReply{Recovery: cmd.Recovery, OrphanReleaseReply: base, Context: seam.NativeAbandonContext{ReceiptID: base.ReceiptID, OperationID: base.OperationID, ConversationID: base.ConversationID, HeadID: base.HeadID, Generation: base.Generation, Authority: *c.authority, CredentialSource: c.decision.CredentialSource}}
	raw, err := json.Marshal(reply)
	if err != nil {
		return reply, err
	}
	traceID := seam.NewOpaqueID()
	if _, err = tx.Exec(ctx, `INSERT INTO conversation_actions(command_id,request_digest,action,operation_id,trace_id,receipt_id,endpoint_id,conversation_id,result_json,created_at) VALUES(?,?,?,?,?,?,?,?,?,?)`, cmd.CommandID, digest, nativeOrphanAction, base.ActionOperationID, traceID, base.ReceiptID, cmd.Endpoint.EndpointID, cmd.ConversationID, string(raw), now.Format(time.RFC3339Nano)); err != nil {
		return reply, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO orphan_releases(command_id,source_operation_id,prior_observation_id,fresh_observation_id) VALUES(?,?,?,?)`, cmd.CommandID, cmd.OperationID, cmd.ObservationID, freshView.ObservationID); err != nil {
		return reply, err
	}
	frame := seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: cmd.ConversationID}, OperationID: cmd.OperationID, SchemaVersion: seam.SchemaNativeOrphanAbandoned, EventKey: nativeOrphanAction + ":" + string(base.ReceiptID), Payload: raw, CreatedAt: now}
	if err = validateNativeOrphanFrameTx(ctx, tx, frame); err != nil {
		return reply, err
	}
	if _, err = appendCanonicalFrameTx(ctx, tx, frame, nil); err != nil {
		return reply, err
	}
	result, err := tx.Exec(ctx, `UPDATE dispatch_intents SET active=0,state='abandoned_unknown',terminal_at=?,terminal_reason='native_local_owner_abandoned_remote_unknown' WHERE operation_id=? AND active=1 AND expected_head_id=? AND expected_generation=?`, now.Format(time.RFC3339Nano), cmd.OperationID, cmd.ExpectedHeadID, cmd.ExpectedGeneration)
	if err != nil {
		return reply, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return reply, err
	}
	if count != 1 {
		return reply, orphanHeld("dispatch_changed", "The native request changed before local abandonment.")
	}
	result, err = tx.Exec(ctx, `UPDATE provider_attempts SET state='abandoned_unknown' WHERE operation_id=? AND conversation_id=? AND accepted_head=? AND state='pending'`, cmd.OperationID, cmd.ConversationID, cmd.ExpectedHeadID)
	if err != nil {
		return reply, err
	}
	count, err = result.RowsAffected()
	if err != nil {
		return reply, err
	}
	if count != 1 {
		return reply, orphanHeld("native_attempt_changed", "The native provider attempt changed before local abandonment.")
	}
	// Re-read through the same historical authority before committing. A local
	// disposition must never be published if reopening cannot validate it.
	if _, err = readNativeAbandonActionTx(ctx, tx, cmd.OperationID, reply.ReceiptID); err != nil {
		return reply, err
	}
	if err = tx.Commit(); err != nil {
		return reply, err
	}
	s.log.Info("conversation.native_orphan.abandoned", "module", "conversation", "receipt", true, "command_id", cmd.CommandID, "operation_id", cmd.OperationID, "receipt_id", base.ReceiptID, "head_advanced", false, "remote_outcome", "unknown")
	return reply, nil
}

func nativeOrphanActionDigest(cmd seam.OrphanReleaseCommand) (string, error) {
	owner := seam.CatalogActionOwner{CommandID: cmd.CommandID, Endpoint: cmd.Endpoint}
	if cmd.Recovery == nil {
		return actionDigest(nativeOrphanAction, owner, cmd)
	}
	recovery := *cmd.Recovery
	canonical, err := seam.CanonicalWorkerRecoveryArguments(recovery.Call.Arguments)
	if err != nil {
		return "", err
	}
	recovery.Call.Arguments = canonical
	return actionDigest(nativeOrphanAction, owner, struct {
		Command  seam.OrphanReleaseCommand     `json:"command"`
		Recovery seam.WorkerRecoveryInvocation `json:"recovery"`
	}{cmd, recovery})
}

func validateNativeRecoveryAbandonCommand(ctx context.Context, s *Store, cmd seam.OrphanReleaseCommand) error {
	if cmd.CommandID != seam.WorkerRecoveryCommandID(*cmd.Recovery) {
		return recoveryAuthError("worker_recovery_command_identity", "The abandonment command is not the accepted recovery tool command.")
	}
	endpoint, err := s.ValidateWorkerRecoveryInvocation(ctx, *cmd.Recovery, false)
	if err != nil {
		return err
	}
	if endpoint != cmd.Endpoint {
		return recoveryAuthError("worker_recovery_attachment_owner", "The recovery command endpoint does not match its saved attachment owner.")
	}
	if err := validateRecoveryActionArguments(*cmd.Recovery, "abandon_native", cmd.OperationID, cmd.ExpectedHeadID, cmd.ObservationID, cmd.ExpectedGeneration, cmd.AcknowledgeUncertainty); err != nil {
		return err
	}
	return nil
}

func priorNativeOrphanTx(ctx context.Context, q catalogReader, id seam.OpaqueID, digest string) (seam.NativeOrphanReleaseReply, bool, error) {
	var reply seam.NativeOrphanReleaseReply
	var savedDigest, action, raw string
	err := q.QueryRow(ctx, `SELECT request_digest,action,result_json FROM conversation_actions WHERE command_id=?`, id).Scan(&savedDigest, &action, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return reply, false, nil
	}
	if err != nil {
		return reply, false, err
	}
	if action != nativeOrphanAction || savedDigest != digest {
		return reply, false, catalogError(seam.CodeConversationActionConflict, "command_changed", "This command identity already records a different action.")
	}
	if err = json.Unmarshal([]byte(raw), &reply); err != nil {
		return reply, false, err
	}
	validated, err := readNativeAbandonActionTx(ctx, q, reply.OperationID, reply.ReceiptID)
	return validated, true, err
}

func matchingNativeDeadObservationTx(ctx context.Context, q catalogReader, cmd seam.OrphanReleaseCommand, c orphanCandidate) error {
	var request, owner, identity, observation, result, purpose string
	err := q.QueryRow(ctx, `SELECT request_json,owner_json,identity_json,observation_json,result_json,purpose FROM orphan_observations WHERE observation_id=? AND operation_id=? AND conversation_id=? AND head_id=? AND generation=?`, cmd.ObservationID, cmd.OperationID, cmd.ConversationID, cmd.ExpectedHeadID, cmd.ExpectedGeneration).Scan(&request, &owner, &identity, &observation, &result, &purpose)
	if errors.Is(err, sql.ErrNoRows) {
		return orphanHeld("observation_missing", "Check the exact retained native owner before abandoning this request.")
	}
	if err != nil {
		return err
	}
	expected, err := orphanRequestJSON(cmd.OrphanInspectRequest)
	if err != nil {
		return err
	}
	var savedOwner seam.SurfaceEndpoint
	var savedIdentity seam.HostProcessIdentity
	var savedObservation seam.HostProcessObservation
	var savedView seam.OrphanInspection
	if json.Unmarshal([]byte(owner), &savedOwner) != nil || json.Unmarshal([]byte(identity), &savedIdentity) != nil || json.Unmarshal([]byte(observation), &savedObservation) != nil || json.Unmarshal([]byte(result), &savedView) != nil {
		return orphanHeld("observation_invalid", "The retained native owner observation is invalid.")
	}
	if purpose != "native_inspection" || request != string(expected) || savedView.ReleaseAction != "abandon_native" || !savedView.ReleaseAllowed || savedOwner != c.owner || !c.identityKnown || savedIdentity != c.identity || savedObservation.State != "dead" || savedObservation.ObservedAt.IsZero() {
		return orphanHeld("observation_not_matching_dead_owner", "A matching exact dead-host observation is required for this native request.")
	}
	return nil
}

var _ seam.NativeOrphanRecovery = (*Store)(nil)
