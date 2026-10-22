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

type catalogMutation func(context.Context, *ledger.WriteTx, *seam.ConversationMutation) error

// Action identity includes host-stamped ownership even though it is deliberately
// absent from the page wire. An exact retry precedes current-revision checks.
func actionDigest(action string, owner seam.CatalogActionOwner, request any) (string, error) {
	// Creation targets an explicit route or agent. Catalog/config revisions are
	// observations made by the UI, not part of that command's intent.
	switch command := request.(type) {
	case seam.NewConversationCommand:
		if action == "new" {
			command.ExpectedRouteRevision = 0
			request = command
		}
	case seam.NewAgentConversationCommand:
		if action == "agent-new" {
			command.ExpectedConfigRevision = 0
			command.ExpectedDefinitionRevision = 0
			request = command
		}
	case seam.RenameConversationCommand:
		if action == "rename" {
			command.ExpectedMetadataRevision = 0
			request = command
		}
	case seam.PromoteConversationCommand:
		if action == "promote" {
			command.ExpectedRouteRevision = 0
			command.ExpectedHeadID = ""
			command.ExpectedConversationGeneration = 0
			request = command
		}
	}
	return legacyActionDigest(action, owner, request)
}

func legacyActionDigest(action string, owner seam.CatalogActionOwner, request any) (string, error) {
	body, err := json.Marshal(struct {
		Action   string
		Endpoint seam.SurfaceEndpoint
		Request  any
	}{action, owner.Endpoint, request})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]), nil
}

// readCatalogReplay avoids resolving a mutable external dependency before an
// exact retry. catalogAction repeats the check under its writer for races.
func (s *Store) readCatalogReplay(ctx context.Context, action string, owner seam.CatalogActionOwner, request any) (seam.ConversationMutation, bool, error) {
	var out seam.ConversationMutation
	if owner.CommandID == "" {
		return out, false, nil
	}
	digest, err := actionDigest(action, owner, request)
	if err != nil {
		return out, false, err
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, false, err
	}
	var oldDigest, raw, oldAction string
	err = tx.QueryRow(ctx, `SELECT request_digest,result_json,action FROM conversation_actions WHERE command_id=?`, string(owner.CommandID)).Scan(&oldDigest, &raw, &oldAction)
	closeErr := tx.Close()
	if errors.Is(err, sql.ErrNoRows) {
		return out, false, closeErr
	}
	if err != nil {
		return out, false, err
	}
	if closeErr != nil {
		return out, false, closeErr
	}
	if oldAction != action || !catalogDigestMatches(action, owner, request, oldDigest, digest) {
		return out, false, catalogError(seam.CodeConversationActionConflict, "command_changed", "This command identity already records a different conversation action.")
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return out, false, err
	}
	return out, true, nil
}

func (s *Store) catalogAction(ctx context.Context, action string, owner seam.CatalogActionOwner, request any, apply catalogMutation) (result seam.ConversationMutation, err error) {
	defer func() {
		if err == nil || errors.Is(err, errAgentConfigChangedDuringCreate) {
			return
		}
		code := seam.CodeProtocolUnqualified
		var typed seam.TypedError
		if errors.As(err, &typed) {
			code = typed.Code
		}
		s.log.Warn("conversation: action refused", "module", "conversation", "action", action,
			"command_id", owner.CommandID, "endpoint_id", owner.Endpoint.EndpointID,
			"endpoint_generation", owner.Endpoint.Generation, "code", code, "cause", typed.UnderlyingCause.Type)
	}()
	if owner.CommandID == "" {
		return result, catalogError(seam.CodeConversationActionConflict, "command_missing", "A conversation action requires a command identity.")
	}
	digest, err := actionDigest(action, owner, request)
	if err != nil {
		return result, err
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	var previousDigest, previousJSON, previousAction string
	err = tx.QueryRow(ctx, `SELECT request_digest,result_json,action FROM conversation_actions WHERE command_id=?`, string(owner.CommandID)).Scan(&previousDigest, &previousJSON, &previousAction)
	if err == nil {
		if previousAction != action || !catalogDigestMatches(action, owner, request, previousDigest, digest) {
			return result, catalogError(seam.CodeConversationActionConflict, "command_changed", "This command identity already records a different conversation action.")
		}
		if err = json.Unmarshal([]byte(previousJSON), &result); err != nil {
			return result, err
		}
		s.log.Info("conversation: action replayed", "module", "conversation", "receipt", true,
			"action", action, "command_id", owner.CommandID, "operation_id", result.OperationID,
			"receipt_id", result.ReceiptID, "conversation_id", result.Conversation.ConversationID,
			"presentation_revision", result.PresentationRevision, "replaced_pin_count", len(result.PresentationUpdates))
		return result, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return result, err
	}
	var used int
	if err = tx.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM operations WHERE command_id=?) +
		(SELECT count(*) FROM dispatch_intents WHERE command_id=?)`, string(owner.CommandID), string(owner.CommandID)).Scan(&used); err != nil {
		return result, err
	}
	if used != 0 {
		return result, catalogError(seam.CodeConversationActionConflict, "command_used_by_operation", "This command identity already belongs to a message operation.")
	}
	if err = requireEndpointTx(ctx, tx, owner.Endpoint); err != nil {
		return result, err
	}
	result = seam.ConversationMutation{CommandID: owner.CommandID, OperationID: seam.NewOpaqueID(),
		TraceID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(), Action: action, CreatedAt: time.Now().UTC()}
	result.StandingRoute, _, err = ensureRouteTx(ctx, tx)
	if err != nil {
		return result, err
	}
	if err = apply(ctx, tx, &result); err != nil {
		return result, err
	}
	result.StandingRoute, err = routeTx(ctx, tx)
	if err != nil {
		return result, err
	}
	result.CatalogRevision, err = catalogRevisionTx(ctx, tx)
	if err != nil {
		return result, err
	}
	body, err := json.Marshal(result)
	if err != nil {
		return result, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO conversation_actions(command_id,request_digest,action,operation_id,trace_id,receipt_id,endpoint_id,conversation_id,result_json,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)`, string(owner.CommandID), digest, action, string(result.OperationID), string(result.TraceID), string(result.ReceiptID), string(owner.Endpoint.EndpointID), string(result.Conversation.ConversationID), string(body), result.CreatedAt.Format(time.RFC3339Nano))
	if err != nil {
		return result, err
	}
	if err = tx.Commit(); err != nil {
		return result, err
	}
	s.log.Info("conversation: action committed", "module", "conversation", "receipt", true,
		"action", action, "operation_id", result.OperationID, "trace_id", result.TraceID,
		"command_id", result.CommandID, "receipt_id", result.ReceiptID, "endpoint_id", owner.Endpoint.EndpointID,
		"conversation_id", result.Conversation.ConversationID, "head_id", result.Conversation.HeadID,
		"generation", result.Conversation.Generation, "standing_route_id", result.StandingRoute.RouteID,
		"route_revision", result.StandingRoute.Revision, "catalog_revision", result.CatalogRevision,
		"presentation_revision", result.PresentationRevision, "replaced_pin_count", len(result.PresentationUpdates))
	return result, nil
}

func catalogDigestMatches(action string, owner seam.CatalogActionOwner, request any, stored, current string) bool {
	if stored == current {
		return true
	}
	// Previously accepted commands used a digest containing the caller's
	// revision. Their exact retries remain readable after this wire change.
	legacy, err := legacyActionDigest(action, owner, request)
	return err == nil && stored == legacy
}

func checkRoute(r seam.StandingRoute, id seam.OpaqueID, revision int64) error {
	if r.RouteID != id || r.Revision != revision {
		return catalogError(seam.CodeStandingRouteStale, "route_revision_mismatch", "The standing route has changed; refresh it before this action.")
	}
	return nil
}

func checkRouteIdentity(r seam.StandingRoute, id seam.OpaqueID) error {
	if r.RouteID != id {
		return catalogError(seam.CodeStandingRouteStale, "route_identity_changed", "The standing route identity changed; select its current route.")
	}
	return nil
}

func selectRouteTx(ctx context.Context, tx *ledger.WriteTx, r seam.StandingRoute, target seam.OpaqueID) error {
	changed, err := tx.Exec(ctx, `UPDATE standing_routes SET conversation_id=?,route_revision=route_revision+1 WHERE standing_route_id=? AND route_revision=?`, string(target), string(r.RouteID), r.Revision)
	if err != nil {
		return err
	}
	n, err := changed.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return catalogError(seam.CodeStandingRouteStale, "route_revision_mismatch", "The standing route changed before this action could commit.")
	}
	return bumpCatalogRevisionTx(ctx, tx)
}
