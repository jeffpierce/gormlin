package conversation

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// SelectAgentRoute changes only the addressed non-prime route. The typed
// result is persisted in conversation_actions so replay returns the original
// route receipt, even if a later selection has moved that route again.
func (s *Store) SelectAgentRoute(ctx context.Context, cmd seam.SelectAgentRouteCommand) (result seam.AgentRouteMutation, err error) {
	defer func() {
		if err != nil {
			s.log.Warn("agent route selection refused", "module", "conversation", "command_id", cmd.CommandID, "standing_agent_id", cmd.StandingAgentID, "cause", err.Error())
			return
		}
		s.log.Info("agent route selection observed", "module", "conversation", "receipt", true, "command_id", result.CommandID, "receipt_id", result.ReceiptID, "standing_agent_id", cmd.StandingAgentID, "standing_route_id", result.AgentRoute.RouteID, "route_revision", result.AgentRoute.Revision, "conversation_id", result.AgentRoute.Target.ConversationID)
	}()
	if cmd.StandingAgentID == "" || cmd.StandingAgentID == seam.OpaqueID(StandingAgentID) {
		return result, catalogError(seam.CodeAgentUnavailable, "prime_route_legacy", "The prime route uses the existing New/Promote actions.")
	}
	if cmd.ExpectedRouteRevision < 0 || cmd.ExpectedConversationGeneration < 0 ||
		!boundedIdentity(string(cmd.StandingAgentID), 512) || !boundedIdentity(string(cmd.ConversationID), 512) ||
		!boundedIdentity(string(cmd.ExpectedHeadID), 512) {
		return result, catalogError(seam.CodeProtocolUnqualified, "agent_route_command_invalid", "The agent route selection is incomplete or invalid.")
	}
	if cmd.CommandID == "" {
		return result, catalogError(seam.CodeConversationActionConflict, "command_missing", "A conversation action requires a command identity.")
	}
	digest, err := agentRouteDigest(cmd)
	if err != nil {
		return result, err
	}
	preparedRevision, preparedAgent, prepareErr := s.prepareCurrentAgentDefinition(ctx, cmd.StandingAgentID)
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	if err = requireEndpointTx(ctx, tx, cmd.Endpoint); err != nil {
		return result, err
	}
	var previousDigest, previousJSON, previousAction, previousPrincipal string
	err = tx.QueryRow(ctx, `SELECT a.request_digest,a.result_json,a.action,e.principal_id FROM conversation_actions a JOIN surface_endpoints e ON e.endpoint_id=a.endpoint_id WHERE a.command_id=?`, string(cmd.CommandID)).Scan(&previousDigest, &previousJSON, &previousAction, &previousPrincipal)
	if err == nil {
		if previousAction != agentRouteAction || previousDigest != digest || previousPrincipal != string(cmd.Endpoint.PrincipalID) {
			return result, catalogError(seam.CodeConversationActionConflict, "command_changed", "This command identity already records a different conversation action.")
		}
		if err = json.Unmarshal([]byte(previousJSON), &result); err != nil {
			return result, err
		}
		return result, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return result, err
	}
	var used int
	if err = tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM operations WHERE command_id=?) + (SELECT count(*) FROM dispatch_intents WHERE command_id=?)`, string(cmd.CommandID), string(cmd.CommandID)).Scan(&used); err != nil {
		return result, err
	}
	if used != 0 {
		return result, catalogError(seam.CodeConversationActionConflict, "command_used_by_operation", "This command identity already belongs to a message operation.")
	}
	if prepareErr != nil {
		return result, prepareErr
	}
	if err = requireEndpointTx(ctx, tx, cmd.Endpoint); err != nil {
		return result, err
	}
	snapshot, err := activeConfigTx(ctx, tx)
	if err != nil {
		return result, err
	}
	if s.standingAuthority != nil && snapshot.Revision != preparedRevision {
		return result, catalogError(seam.CodeConfigStale, "agent_config_changed", "Agent configuration changed before route selection. Refresh and try again.")
	}
	definition, err := s.configResolveEnabledAgentTx(ctx, tx, snapshot.Revision, cmd.StandingAgentID, preparedAgent)
	if err != nil {
		return result, err
	}
	if definition == nil || !definition.Enabled {
		return result, catalogError(seam.CodeAgentDisabled, "agent_disabled", "This standing-agent is disabled or unconfigured.")
	}
	current, routeErr := agentRouteTx(ctx, tx, cmd.StandingAgentID)
	if errors.Is(routeErr, sql.ErrNoRows) {
		if cmd.ExpectedRouteRevision != 0 {
			return result, catalogError(seam.CodeStandingRouteStale, "route_missing", "The standing-agent route is absent; refresh before selecting it.")
		}
		current = seam.StandingRoute{RouteID: seam.NewOpaqueID(), RouteKey: string(cmd.StandingAgentID), Revision: 1}
	} else if routeErr != nil {
		return result, routeErr
	} else if current.Revision != cmd.ExpectedRouteRevision || cmd.ExpectedRouteRevision == 0 {
		return result, catalogError(seam.CodeStandingRouteStale, "route_revision_mismatch", "The standing-agent route changed; refresh it before selecting a target.")
	}
	target, err := coordinateTx(ctx, tx, cmd.ConversationID)
	if err != nil {
		return result, err
	}
	if target.StandingAgentID != cmd.StandingAgentID || target.HeadID != cmd.ExpectedHeadID || target.Generation != cmd.ExpectedConversationGeneration {
		return result, catalogError(seam.CodeGenerationStale, "agent_route_target_stale", "The selected conversation head changed; refresh before selecting it.")
	}
	changedTarget := routeErr != nil || current.Target.ConversationID != target.ConversationID
	current.Target = target
	if routeErr != nil {
		_, err = tx.Exec(ctx, `INSERT INTO standing_routes(standing_route_id,route_key,standing_agent_id,conversation_id,route_revision,created_at) VALUES(?,?,?,?,1,?)`, string(current.RouteID), current.RouteKey, string(cmd.StandingAgentID), string(target.ConversationID), time.Now().UTC().Format(time.RFC3339Nano))
	} else if changedTarget {
		var changed sql.Result
		changed, err = tx.Exec(ctx, `UPDATE standing_routes SET conversation_id=?,route_revision=route_revision+1 WHERE standing_route_id=? AND route_revision=? AND standing_agent_id=?`, string(target.ConversationID), string(current.RouteID), current.Revision, string(cmd.StandingAgentID))
		if err == nil {
			var count int64
			count, err = changed.RowsAffected()
			if err == nil && count != 1 {
				err = catalogError(seam.CodeStandingRouteStale, "route_revision_mismatch", "The standing-agent route changed before this action could commit.")
			}
		}
		current.Revision++
	}
	if err != nil {
		return result, err
	}
	if changedTarget {
		if err = bumpCatalogRevisionTx(ctx, tx); err != nil {
			return result, err
		}
	}
	result = seam.AgentRouteMutation{CommandID: cmd.CommandID, OperationID: seam.NewOpaqueID(), TraceID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(), Action: agentRouteAction, AgentRoute: current, CreatedAt: time.Now().UTC()}
	result.CatalogRevision, err = catalogRevisionTx(ctx, tx)
	if err != nil {
		return result, err
	}
	body, err := json.Marshal(result)
	if err != nil {
		return result, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO conversation_actions(command_id,request_digest,action,operation_id,trace_id,receipt_id,endpoint_id,conversation_id,result_json,created_at) VALUES(?,?,?,?,?,?,?,?,?,?)`, string(cmd.CommandID), digest, agentRouteAction, string(result.OperationID), string(result.TraceID), string(result.ReceiptID), string(cmd.Endpoint.EndpointID), string(target.ConversationID), string(body), result.CreatedAt.Format(time.RFC3339Nano)); err != nil {
		return result, err
	}
	if err = tx.Commit(); err != nil {
		return result, err
	}
	return result, nil
}

func agentRouteDigest(command seam.SelectAgentRouteCommand) (string, error) {
	body, err := json.Marshal(struct {
		Action    string
		Principal seam.OpaqueID
		Command   seam.SelectAgentRouteCommand
	}{agentRouteAction, command.Endpoint.PrincipalID, command})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]), nil
}

func (s *Store) configResolveEnabledAgentTx(ctx context.Context, tx *ledger.WriteTx, revision uint64, id seam.OpaqueID, prepared *config.PreparedStandingAgent) (*seam.StandingAgentDefinition, error) {
	definition, err := s.verifyAgentDefinitionTx(ctx, tx, revision, id, prepared)
	if err != nil {
		return nil, err
	}
	if definition == nil {
		return nil, catalogError(seam.CodeAgentUnavailable, "agent_unconfigured", "The standing-agent is not configured at the active revision.")
	}
	if !definition.Enabled {
		return definition, catalogError(seam.CodeAgentDisabled, "agent_disabled", "This standing-agent is disabled.")
	}
	return definition, nil
}
