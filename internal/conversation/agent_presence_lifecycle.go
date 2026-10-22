package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) RenewAgentPresence(ctx context.Context, cmd seam.AgentPresenceRenewCommand) (out seam.AgentPresenceMutation, err error) {
	if err = presenceCommandID(cmd.CommandID); err != nil {
		return out, err
	}
	if cmd.RegistrationID == "" || cmd.ExpectedLeaseRevision < 1 {
		return out, catalogError(seam.CodeProtocolUnqualified, "presence_renew_invalid", "The presence renewal is incomplete.")
	}
	if err = validatePresenceLease(cmd.LeaseSeconds); err != nil {
		return out, err
	}
	if cmd.LeaseSeconds == 0 {
		cmd.LeaseSeconds = presenceDefaultLease
	}
	digest, err := presenceDigest(presenceRenewAction, cmd)
	if err != nil {
		return out, err
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = requireEndpointTx(ctx, tx, cmd.Endpoint); err != nil {
		return out, err
	}
	if replay, replayErr := presenceActionReplay(ctx, tx, cmd.CommandID, cmd.Endpoint.PrincipalID, cmd.Endpoint, presenceRenewAction, digest, &out); replayErr != nil || replay {
		return out, replayErr
	}
	used, err := presenceCommandUsed(ctx, tx, cmd.CommandID)
	if err != nil {
		return out, err
	}
	if used {
		return out, catalogError(seam.CodeConversationActionConflict, "presence_command_used", "This command identity already belongs to another operation.")
	}
	view, err := readPresenceTx(ctx, tx, cmd.RegistrationID, cmd.Endpoint.PrincipalID)
	if err != nil {
		return out, err
	}
	if view.Endpoint != cmd.Endpoint || view.State != seam.PresenceRegistered || view.LeaseRevision != cmd.ExpectedLeaseRevision || !view.ExpiresAt.After(time.Now().UTC()) {
		return out, catalogError(seam.CodePresenceLeaseStale, "presence_lease_stale", "The presence lease is retired, expired, or has changed.")
	}
	now := time.Now().UTC()
	expires := now.Add(time.Duration(cmd.LeaseSeconds) * time.Second)
	result, err := tx.Exec(ctx, `UPDATE agent_presence_registrations SET lease_revision=lease_revision+1,expires_at=?,renewed_at=? WHERE registration_id=? AND principal_id=? AND endpoint_id=? AND endpoint_generation=? AND state='registered' AND lease_revision=? AND expires_at>?`, expires.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano), string(cmd.RegistrationID), string(cmd.Endpoint.PrincipalID), string(cmd.Endpoint.EndpointID), cmd.Endpoint.Generation, cmd.ExpectedLeaseRevision, now.Format(time.RFC3339Nano))
	if err != nil {
		return out, err
	}
	if count, _ := result.RowsAffected(); count != 1 {
		return out, catalogError(seam.CodePresenceLeaseStale, "presence_lease_race", "The presence lease changed before renewal committed.")
	}
	view.LeaseRevision++
	view.ExpiresAt = expires
	view.RenewedAt = now
	view.ObservedAt = now
	out = seam.AgentPresenceMutation{CommandID: cmd.CommandID, ReceiptID: seam.NewOpaqueID(), Action: presenceRenewAction, Registration: view, CreatedAt: now}
	if err = writePresenceAction(ctx, tx, cmd.CommandID, cmd.Endpoint, presenceRenewAction, digest, cmd.RegistrationID, out); err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	s.log.Debug("conversation: agent presence renewed", "module", "conversation", "receipt", true, "command_id", cmd.CommandID, "receipt_id", out.ReceiptID, "registration_id", out.Registration.RegistrationID, "endpoint_id", cmd.Endpoint.EndpointID, "endpoint_generation", cmd.Endpoint.Generation, "lease_revision", out.Registration.LeaseRevision)
	return out, nil
}

func (s *Store) WithdrawAgentPresence(ctx context.Context, cmd seam.AgentPresenceWithdrawCommand) (out seam.AgentPresenceMutation, err error) {
	if err = presenceCommandID(cmd.CommandID); err != nil {
		return out, err
	}
	if cmd.RegistrationID == "" || cmd.ExpectedLeaseRevision < 1 {
		return out, catalogError(seam.CodeProtocolUnqualified, "presence_withdraw_invalid", "The presence withdrawal is incomplete.")
	}
	digest, err := presenceDigest(presenceWithdrawAction, cmd)
	if err != nil {
		return out, err
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = requireEndpointTx(ctx, tx, cmd.Endpoint); err != nil {
		return out, err
	}
	if replay, replayErr := presenceActionReplay(ctx, tx, cmd.CommandID, cmd.Endpoint.PrincipalID, cmd.Endpoint, presenceWithdrawAction, digest, &out); replayErr != nil || replay {
		return out, replayErr
	}
	used, err := presenceCommandUsed(ctx, tx, cmd.CommandID)
	if err != nil {
		return out, err
	}
	if used {
		return out, catalogError(seam.CodeConversationActionConflict, "presence_command_used", "This command identity already belongs to another operation.")
	}
	view, err := readPresenceTx(ctx, tx, cmd.RegistrationID, cmd.Endpoint.PrincipalID)
	if err != nil {
		return out, err
	}
	if view.Endpoint != cmd.Endpoint || view.State != seam.PresenceRegistered || view.LeaseRevision != cmd.ExpectedLeaseRevision {
		return out, catalogError(seam.CodePresenceLeaseStale, "presence_withdraw_stale", "The presence registration is retired or has changed.")
	}
	now := time.Now().UTC()
	result, err := tx.Exec(ctx, `UPDATE agent_presence_registrations SET state='withdrawn',withdrawn_at=? WHERE registration_id=? AND principal_id=? AND endpoint_id=? AND endpoint_generation=? AND state='registered' AND lease_revision=?`, now.Format(time.RFC3339Nano), string(cmd.RegistrationID), string(cmd.Endpoint.PrincipalID), string(cmd.Endpoint.EndpointID), cmd.Endpoint.Generation, cmd.ExpectedLeaseRevision)
	if err != nil {
		return out, err
	}
	if count, _ := result.RowsAffected(); count != 1 {
		return out, catalogError(seam.CodePresenceLeaseStale, "presence_withdraw_race", "The presence registration changed before withdrawal committed.")
	}
	view.State = seam.PresenceWithdrawn
	view.WithdrawnAt = &now
	view.ObservedAt = now
	out = seam.AgentPresenceMutation{CommandID: cmd.CommandID, ReceiptID: seam.NewOpaqueID(), Action: presenceWithdrawAction, Registration: view, CreatedAt: now}
	if err = writePresenceAction(ctx, tx, cmd.CommandID, cmd.Endpoint, presenceWithdrawAction, digest, cmd.RegistrationID, out); err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	s.log.Info("conversation: agent presence withdrawn", "module", "conversation", "receipt", true, "command_id", cmd.CommandID, "receipt_id", out.ReceiptID, "registration_id", out.Registration.RegistrationID, "endpoint_id", cmd.Endpoint.EndpointID, "endpoint_generation", cmd.Endpoint.Generation, "lease_revision", out.Registration.LeaseRevision)
	return out, nil
}

func writePresenceAction(ctx context.Context, tx *ledger.WriteTx, cmd seam.OpaqueID, endpoint seam.SurfaceEndpoint, action, digest string, registration seam.OpaqueID, result seam.AgentPresenceMutation) error {
	raw, err := json.Marshal(result)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO agent_presence_actions(command_id,principal_id,endpoint_id,endpoint_generation,action,request_digest,registration_id,result_json,created_at) VALUES(?,?,?,?,?,?,?,?,?)`, string(cmd), string(endpoint.PrincipalID), string(endpoint.EndpointID), endpoint.Generation, action, digest, string(registration), string(raw), result.CreatedAt.Format(time.RFC3339Nano))
	return err
}

func readPresenceTx(ctx context.Context, q catalogReader, id, principal seam.OpaqueID) (seam.AgentPresenceView, error) {
	var v seam.AgentPresenceView
	var state, expires, renewed, created, withdrawn sql.NullString
	var closed bool
	err := q.QueryRow(ctx, `SELECT p.registration_id,p.principal_id,p.standing_agent_id,p.route_id,p.route_revision,p.conversation_id,p.head_id,p.generation,p.endpoint_id,p.endpoint_generation,p.host_id,p.lease_revision,p.state,p.expires_at,p.renewed_at,p.withdrawn_at,p.created_at,CASE WHEN e.endpoint_id IS NULL OR e.endpoint_generation<>p.endpoint_generation OR e.principal_id<>p.principal_id OR e.host_id<>p.host_id OR e.closed<>0 THEN 1 ELSE 0 END FROM agent_presence_registrations p LEFT JOIN surface_endpoints e ON e.endpoint_id=p.endpoint_id WHERE p.registration_id=? AND p.principal_id=?`, string(id), string(principal)).Scan(&v.RegistrationID, &v.PrincipalID, &v.StandingAgentID, &v.RouteID, &v.RouteRevision, &v.ConversationID, &v.HeadID, &v.Generation, &v.Endpoint.EndpointID, &v.Endpoint.Generation, &v.Endpoint.HostID, &v.LeaseRevision, &state, &expires, &renewed, &withdrawn, &created, &closed)
	if errors.Is(err, sql.ErrNoRows) {
		return v, catalogError(seam.CodePresenceRegistration, "presence_missing", "The presence registration does not exist for this principal.")
	}
	if err != nil {
		return v, err
	}
	v.Endpoint.PrincipalID = v.PrincipalID
	v.State = seam.PresenceState(state.String)
	v.ExpiresAt, err = time.Parse(time.RFC3339Nano, expires.String)
	if err != nil {
		return v, err
	}
	v.RenewedAt, err = time.Parse(time.RFC3339Nano, renewed.String)
	if err != nil {
		return v, err
	}
	if withdrawn.Valid {
		t, parseErr := time.Parse(time.RFC3339Nano, withdrawn.String)
		if parseErr != nil {
			return v, parseErr
		}
		v.WithdrawnAt = &t
	}
	v.ObservedAt = time.Now().UTC()
	if closed || (v.State == seam.PresenceRegistered && !v.ExpiresAt.After(v.ObservedAt)) {
		v.State = seam.PresenceExpiredUnknown
	}
	return v, nil
}
