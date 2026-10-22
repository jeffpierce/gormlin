package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const orphanReleaseAction = "orphan-release"

func (s *Store) ReleaseOrphan(ctx context.Context, cmd seam.OrphanReleaseCommand) (reply seam.OrphanReleaseReply, err error) {
	defer func() {
		if err != nil {
			s.log.Warn("conversation.orphan.release_refused", "module", "conversation", "command_id", cmd.CommandID, "operation_id", cmd.OperationID, "conversation_id", cmd.ConversationID, "observation_id", cmd.ObservationID, "cause", err)
		}
	}()
	if cmd.CommandID == "" {
		return reply, orphanHeld("command_missing", "A release command identity is required.")
	}
	digest, err := actionDigest(orphanReleaseAction, seam.CatalogActionOwner{CommandID: cmd.CommandID, Endpoint: cmd.Endpoint}, cmd)
	if err != nil {
		return reply, err
	}
	rtx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return reply, err
	}
	prior, found, err := priorOrphanReleaseTx(ctx, rtx, cmd.CommandID, digest)
	rtx.Close()
	if err != nil || found {
		return prior, err
	}
	if !cmd.AcknowledgeUncertainty {
		return reply, orphanHeld("uncertainty_not_acknowledged", "Acknowledge that the remote result and external effects may remain unknown before releasing this hold.")
	}
	c, err := s.readOrphan(ctx, cmd.OrphanInspectRequest)
	if err != nil {
		return reply, err
	}
	if !c.ordinary {
		return reply, orphanHeld("native_recovery_required", "This action supports ordinary requests only. Use provider recovery for native requests.")
	}
	rtx, err = s.ledger.BeginRead(ctx)
	if err != nil {
		return reply, err
	}
	err = matchingDeadObservationTx(ctx, rtx, cmd, c)
	rtx.Close()
	if err != nil {
		return reply, err
	}
	// No database transaction spans the operating-system observation.
	fresh := s.observeOwner(ctx, c)
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return reply, err
	}
	defer tx.Rollback()
	prior, found, err = priorOrphanReleaseTx(ctx, tx, cmd.CommandID, digest)
	if err != nil || found {
		return prior, err
	}
	current, err := loadOrphanTx(ctx, tx, cmd.OrphanInspectRequest)
	if err != nil {
		return reply, err
	}
	if !sameOrphanCandidate(current, c) {
		return reply, orphanHeld("owner_changed", "The retained owner changed before release.")
	}
	if err = matchingDeadObservationTx(ctx, tx, cmd, c); err != nil {
		return reply, err
	}
	observation, err := saveOrphanObservationTx(ctx, tx, cmd.OrphanInspectRequest, c, fresh, "release_recheck")
	if err != nil {
		return reply, err
	}
	if !observation.ReleaseAllowed {
		if err = tx.Commit(); err != nil {
			return reply, err
		}
		return reply, orphanHeld("fresh_owner_not_dead", "The original host is running or cannot be verified. Its request remains held.")
	}
	var used int
	if err = tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM operations WHERE command_id=?) + (SELECT count(*) FROM dispatch_intents WHERE command_id=?)`, cmd.CommandID, cmd.CommandID).Scan(&used); err != nil {
		return reply, err
	}
	if used != 0 {
		return reply, catalogError(seam.CodeConversationActionConflict, "command_used_by_operation", "This command identity already belongs to another accepted operation.")
	}
	reply = seam.OrphanReleaseReply{CommandID: cmd.CommandID, ReceiptID: seam.NewOpaqueID(), ActionOperationID: seam.NewOpaqueID(), OperationID: cmd.OperationID, ConversationID: cmd.ConversationID, HeadID: cmd.ExpectedHeadID, Generation: cmd.ExpectedGeneration, Outcome: "released_uncertain", RemoteOutcome: "unknown", CreatedAt: time.Now().UTC(), Message: "The local hold is released. The saved request and partial response remain here; the remote result and external effects are still unknown. Your next message starts from the unchanged saved conversation."}
	raw, err := json.Marshal(reply)
	if err != nil {
		return reply, err
	}
	traceID := seam.NewOpaqueID()
	_, err = tx.Exec(ctx, `INSERT INTO conversation_actions(command_id,request_digest,action,operation_id,trace_id,receipt_id,endpoint_id,conversation_id,result_json,created_at) VALUES(?,?,?,?,?,?,?,?,?,?)`, cmd.CommandID, digest, orphanReleaseAction, reply.ActionOperationID, traceID, reply.ReceiptID, cmd.Endpoint.EndpointID, cmd.ConversationID, string(raw), reply.CreatedAt.Format(time.RFC3339Nano))
	if err != nil {
		return reply, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO orphan_releases(command_id,source_operation_id,prior_observation_id,fresh_observation_id) VALUES(?,?,?,?)`, cmd.CommandID, cmd.OperationID, cmd.ObservationID, observation.ObservationID)
	if err != nil {
		return reply, err
	}
	_, err = appendFrameTx(ctx, tx, seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: cmd.ConversationID}, OperationID: cmd.OperationID, SchemaVersion: seam.SchemaOrphanReleased, EventKey: orphanReleaseAction + ":" + string(reply.ReceiptID), Payload: raw, CreatedAt: reply.CreatedAt})
	if err != nil {
		return reply, err
	}
	result, err := tx.Exec(ctx, `UPDATE dispatch_intents SET active=0,state='abandoned_unknown',terminal_at=?,terminal_reason='explicit_dead_owner_release_remote_unknown' WHERE operation_id=? AND active=1 AND expected_head_id=? AND expected_generation=?`, reply.CreatedAt.Format(time.RFC3339Nano), cmd.OperationID, cmd.ExpectedHeadID, cmd.ExpectedGeneration)
	if err != nil {
		return reply, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return reply, err
	}
	if n != 1 {
		return reply, orphanHeld("dispatch_changed", "The retained request changed before release.")
	}
	if err = tx.Commit(); err != nil {
		return reply, err
	}
	s.log.Info("conversation.orphan.released", "module", "conversation", "receipt", true, "command_id", cmd.CommandID, "operation_id", cmd.OperationID, "action_operation_id", reply.ActionOperationID, "trace_id", traceID, "receipt_id", reply.ReceiptID, "conversation_id", cmd.ConversationID, "head_id", cmd.ExpectedHeadID, "generation", cmd.ExpectedGeneration, "prior_observation_id", cmd.ObservationID, "fresh_observation_id", observation.ObservationID, "remote_outcome", "unknown", "head_advanced", false)
	return reply, nil
}

func priorOrphanReleaseTx(ctx context.Context, q catalogReader, id seam.OpaqueID, digest string) (seam.OrphanReleaseReply, bool, error) {
	var reply seam.OrphanReleaseReply
	var savedDigest, action, raw string
	err := q.QueryRow(ctx, `SELECT request_digest,action,result_json FROM conversation_actions WHERE command_id=?`, id).Scan(&savedDigest, &action, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return reply, false, nil
	}
	if err != nil {
		return reply, false, err
	}
	if action != orphanReleaseAction || savedDigest != digest {
		return reply, false, catalogError(seam.CodeConversationActionConflict, "command_changed", "This command identity already records a different action.")
	}
	if err = json.Unmarshal([]byte(raw), &reply); err != nil {
		return reply, false, err
	}
	return reply, true, nil
}

func matchingDeadObservationTx(ctx context.Context, q catalogReader, cmd seam.OrphanReleaseCommand, c orphanCandidate) error {
	var request, owner, identity, observation, purpose string
	err := q.QueryRow(ctx, `SELECT request_json,owner_json,identity_json,observation_json,purpose FROM orphan_observations WHERE observation_id=? AND operation_id=? AND conversation_id=? AND head_id=? AND generation=?`, cmd.ObservationID, cmd.OperationID, cmd.ConversationID, cmd.ExpectedHeadID, cmd.ExpectedGeneration).Scan(&request, &owner, &identity, &observation, &purpose)
	if errors.Is(err, sql.ErrNoRows) {
		return orphanHeld("observation_missing", "Check the exact retained owner before releasing this hold.")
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
	if err = json.Unmarshal([]byte(owner), &savedOwner); err != nil {
		return err
	}
	if err = json.Unmarshal([]byte(identity), &savedIdentity); err != nil {
		return err
	}
	if err = json.Unmarshal([]byte(observation), &savedObservation); err != nil {
		return err
	}
	if purpose != "inspection" || request != string(expected) || savedOwner != c.owner || !c.identityKnown || savedIdentity != c.identity || savedObservation.State != "dead" || savedObservation.ObservedAt.IsZero() {
		return orphanHeld("observation_not_matching_dead_owner", "A matching dead-owner inspection is required for this exact attachment and saved conversation.")
	}
	return nil
}
