package conversation

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	presenceRegisterAction = "agent-presence-register"
	presenceRenewAction    = "agent-presence-renew"
	presenceWithdrawAction = "agent-presence-withdraw"
	presenceDefaultLease   = int64(30)
	presenceMinLease       = int64(5)
	presenceMaxLease       = int64(300)
)

func presenceDigest(action string, request any) (string, error) {
	body, err := json.Marshal(struct {
		Action  string
		Request any
	}{action, request})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]), nil
}

func validatePresenceLease(seconds int64) error {
	if seconds == 0 {
		return nil
	}
	if seconds < presenceMinLease || seconds > presenceMaxLease {
		return catalogError(seam.CodeProtocolUnqualified, "presence_lease_invalid", "The presence lease duration is outside the bounded host range.")
	}
	return nil
}

func presenceCommandID(id seam.OpaqueID) error {
	if id == "" || !boundedIdentity(string(id), 512) {
		return catalogError(seam.CodePresenceRegistration, "presence_command_invalid", "A presence command requires a bounded command identity.")
	}
	return nil
}

func presenceActionReplay(ctx context.Context, tx *ledger.WriteTx, cmd seam.OpaqueID, principal seam.OpaqueID, endpoint seam.SurfaceEndpoint, action, digest string, out *seam.AgentPresenceMutation) (bool, error) {
	var oldDigest, raw, oldAction, oldPrincipal, oldEndpoint string
	var oldGeneration int64
	err := tx.QueryRow(ctx, `SELECT request_digest,result_json,action,principal_id,endpoint_id,endpoint_generation FROM agent_presence_actions WHERE command_id=?`, string(cmd)).
		Scan(&oldDigest, &raw, &oldAction, &oldPrincipal, &oldEndpoint, &oldGeneration)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if oldDigest != digest || oldAction != action || oldPrincipal != string(principal) || oldEndpoint != string(endpoint.EndpointID) || oldGeneration != endpoint.Generation {
		return false, catalogError(seam.CodeConversationActionConflict, "presence_command_changed", "This presence command identity already records a different request.")
	}
	if err := json.Unmarshal([]byte(raw), out); err != nil {
		return false, err
	}
	return true, nil
}

func presenceCommandUsed(ctx context.Context, tx *ledger.WriteTx, id seam.OpaqueID) (bool, error) {
	var used int
	err := tx.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM operations WHERE command_id=?) +
		(SELECT count(*) FROM dispatch_intents WHERE command_id=?) +
		(SELECT count(*) FROM conversation_actions WHERE command_id=? )`, string(id), string(id), string(id)).Scan(&used)
	return used != 0, err
}

func presenceRouteSnapshotTx(ctx context.Context, tx *ledger.WriteTx, cmd seam.AgentPresenceRegisterCommand) error {
	current, err := agentRouteTx(ctx, tx, cmd.StandingAgentID)
	if errors.Is(err, sql.ErrNoRows) {
		return catalogError(seam.CodeAgentUnavailable, "presence_route_missing", "The standing-agent has no canonical route.")
	}
	if err != nil {
		return err
	}
	if current.RouteID != cmd.RouteID || current.Revision != cmd.RouteRevision {
		return catalogError(seam.CodeStandingRouteStale, "presence_route_stale", "The canonical route changed before presence registration.")
	}
	if current.Target.ConversationID != cmd.ConversationID || current.Target.HeadID != cmd.HeadID || current.Target.Generation != cmd.Generation {
		return catalogError(seam.CodeGenerationStale, "presence_target_stale", "The canonical conversation head changed before presence registration.")
	}
	return nil
}

func (s *Store) RegisterAgentPresence(ctx context.Context, cmd seam.AgentPresenceRegisterCommand) (out seam.AgentPresenceMutation, err error) {
	if err = presenceCommandID(cmd.CommandID); err != nil {
		return out, err
	}
	if cmd.StandingAgentID == "" || cmd.RouteID == "" || cmd.ConversationID == "" || cmd.HeadID == "" || cmd.RouteRevision < 1 || cmd.Generation < 0 {
		return out, catalogError(seam.CodeProtocolUnqualified, "presence_request_incomplete", "The presence route snapshot is incomplete.")
	}
	if err = validatePresenceLease(cmd.LeaseSeconds); err != nil {
		return out, err
	}
	if cmd.LeaseSeconds == 0 {
		cmd.LeaseSeconds = presenceDefaultLease
	}
	digest, err := presenceDigest(presenceRegisterAction, cmd)
	if err != nil {
		return out, err
	}
	preparedRevision, preparedAgent, prepareErr := s.prepareCurrentAgentDefinition(ctx, cmd.StandingAgentID)
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = requireEndpointTx(ctx, tx, cmd.Endpoint); err != nil {
		return out, err
	}
	if replay, replayErr := presenceActionReplay(ctx, tx, cmd.CommandID, cmd.Endpoint.PrincipalID, cmd.Endpoint, presenceRegisterAction, digest, &out); replayErr != nil || replay {
		return out, replayErr
	}
	used, err := presenceCommandUsed(ctx, tx, cmd.CommandID)
	if err != nil {
		return out, err
	}
	if used {
		return out, catalogError(seam.CodeConversationActionConflict, "presence_command_used", "This command identity already belongs to another operation.")
	}
	if prepareErr != nil {
		return out, prepareErr
	}
	var active int
	now := time.Now().UTC()
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM agent_presence_registrations WHERE principal_id=? AND endpoint_id=? AND endpoint_generation=? AND state='registered' AND expires_at>?`, string(cmd.Endpoint.PrincipalID), string(cmd.Endpoint.EndpointID), cmd.Endpoint.Generation, now.Format(time.RFC3339Nano)).Scan(&active); err != nil {
		return out, err
	}
	if active >= 128 {
		return out, catalogError(seam.CodeProtocolUnqualified, "presence_assignment_limit", "This host endpoint already has the maximum 128 active agent assignments.")
	}
	snapshot, err := activeConfigTx(ctx, tx)
	if err != nil {
		return out, err
	}
	if s.standingAuthority != nil && snapshot.Revision != preparedRevision {
		return out, catalogError(seam.CodeConfigStale, "agent_config_changed", "Agent configuration changed before presence registration. Refresh and try again.")
	}
	if _, err = s.configResolveEnabledAgentTx(ctx, tx, snapshot.Revision, cmd.StandingAgentID, preparedAgent); err != nil {
		return out, err
	}
	if err = presenceRouteSnapshotTx(ctx, tx, cmd); err != nil {
		return out, err
	}
	view := seam.AgentPresenceView{RegistrationID: seam.NewOpaqueID(), PrincipalID: cmd.Endpoint.PrincipalID, StandingAgentID: cmd.StandingAgentID, RouteID: cmd.RouteID, RouteRevision: cmd.RouteRevision, ConversationID: cmd.ConversationID, HeadID: cmd.HeadID, Generation: cmd.Generation, Endpoint: cmd.Endpoint, LeaseRevision: 1, State: seam.PresenceRegistered, ExpiresAt: now.Add(time.Duration(cmd.LeaseSeconds) * time.Second), RenewedAt: now, ObservedAt: now}
	if _, err = tx.Exec(ctx, `INSERT INTO agent_presence_registrations(registration_id,principal_id,standing_agent_id,route_id,route_revision,conversation_id,head_id,generation,endpoint_id,endpoint_generation,host_id,lease_revision,state,expires_at,renewed_at,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, string(view.RegistrationID), string(view.PrincipalID), string(view.StandingAgentID), string(view.RouteID), view.RouteRevision, string(view.ConversationID), string(view.HeadID), view.Generation, string(view.Endpoint.EndpointID), view.Endpoint.Generation, string(view.Endpoint.HostID), view.LeaseRevision, string(view.State), view.ExpiresAt.Format(time.RFC3339Nano), view.RenewedAt.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano)); err != nil {
		return out, err
	}
	out = seam.AgentPresenceMutation{CommandID: cmd.CommandID, ReceiptID: seam.NewOpaqueID(), Action: presenceRegisterAction, Registration: view, CreatedAt: now}
	if err = writePresenceAction(ctx, tx, cmd.CommandID, cmd.Endpoint, presenceRegisterAction, digest, view.RegistrationID, out); err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	s.log.Info("conversation: agent presence registered", "module", "conversation", "receipt", true, "agent_id", cmd.StandingAgentID, "registration_id", view.RegistrationID, "endpoint_id", cmd.Endpoint.EndpointID, "route_revision", cmd.RouteRevision)
	return out, nil
}
