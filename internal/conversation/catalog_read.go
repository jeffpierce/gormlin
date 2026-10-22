package conversation

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type catalogReader interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}

func catalogError(code seam.Code, reason, message string) error {
	return seam.TypedError{Code: code, Phase: seam.PhaseValidation, Retryability: seam.RetryReconcileFirst,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message: message, UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation", Type: reason}}
}

func coordinateTx(ctx context.Context, q catalogReader, id seam.OpaqueID) (seam.ConversationCoordinate, error) {
	var c seam.ConversationCoordinate
	err := q.QueryRow(ctx, `SELECT c.conversation_id,c.standing_agent_id,h.head_id,h.generation
		FROM conversations c JOIN conversation_heads h ON h.conversation_id=c.conversation_id
		WHERE c.conversation_id=? ORDER BY h.generation DESC LIMIT 1`, string(id)).
		Scan(&c.ConversationID, &c.StandingAgentID, &c.HeadID, &c.Generation)
	if errors.Is(err, sql.ErrNoRows) {
		return c, catalogError(seam.CodeConversationMissing, "conversation_missing", "The exact conversation has no saved head.")
	}
	return c, err
}

func routeTx(ctx context.Context, q catalogReader) (seam.StandingRoute, error) {
	var r seam.StandingRoute
	var conversationID, agentID seam.OpaqueID
	err := q.QueryRow(ctx, `SELECT standing_route_id,route_key,route_revision,conversation_id,standing_agent_id
		FROM standing_routes WHERE route_key=?`, StandingAgentID).
		Scan(&r.RouteID, &r.RouteKey, &r.Revision, &conversationID, &agentID)
	if err != nil {
		return r, err
	}
	r.Target, err = coordinateTx(ctx, q, conversationID)
	if err == nil && r.Target.StandingAgentID != agentID {
		err = fmt.Errorf("conversation: route %s target owner mismatch", r.RouteID)
	}
	return r, err
}

func catalogRevisionTx(ctx context.Context, q catalogReader) (int64, error) {
	var revision int64
	err := q.QueryRow(ctx, `SELECT revision FROM conversation_catalog_revision WHERE singleton=1`).Scan(&revision)
	return revision, err
}

// agentMainTx reads the addressed agent's canonical route in the caller's
// catalog snapshot. Every standing agent owns an independent Main route.
func agentMainTx(ctx context.Context, q catalogReader, agentID, conversationID seam.OpaqueID) (bool, error) {
	var target seam.OpaqueID
	err := q.QueryRow(ctx, `SELECT conversation_id FROM standing_routes WHERE route_key=? AND standing_agent_id=?`, string(agentID), string(agentID)).Scan(&target)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil && target == conversationID, err
}

func bumpCatalogRevisionTx(ctx context.Context, tx *ledger.WriteTx) error {
	_, err := tx.Exec(ctx, `UPDATE conversation_catalog_revision SET revision=revision+1 WHERE singleton=1`)
	return err
}

var _ seam.ConversationCatalogStore = (*Store)(nil)
