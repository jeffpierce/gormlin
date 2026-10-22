package conversation

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// StandingConflictError applies only to ambiguous legacy initialization:
// multiple conversations without an authoritative standing-route pointer.
type StandingConflictError struct {
	StandingAgentID string
	ConversationIDs []string
}

func (e *StandingConflictError) Error() string {
	if e == nil {
		return "conversation: standing-route initialization conflict"
	}
	return fmt.Sprintf("conversation: legacy standing agent %q has %d candidate conversations and no route: %s", e.StandingAgentID, len(e.ConversationIDs), strings.Join(e.ConversationIDs, ", "))
}

// EnsureStandingMain preserves the old port while resolving the current route.
// Explicit New/Promote may change its target; repeated resolution never does.
func EnsureStandingMain(ctx context.Context, l *ledger.Ledger, log *slog.Logger) (Standing, error) {
	r, err := NewStore(l, log).EnsureStandingRoute(ctx)
	return Standing{StandingAgentID: string(r.Target.StandingAgentID), ConversationID: string(r.Target.ConversationID), HeadID: string(r.Target.HeadID), Generation: int64(r.Target.Generation)}, err
}

func (s *Store) EnsureStandingRoute(ctx context.Context) (seam.StandingRoute, error) {
	if s.ledger == nil {
		return seam.StandingRoute{}, errors.New("conversation: nil ledger")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.StandingRoute{}, err
	}
	defer tx.Rollback()
	r, initialized, err := ensureRouteTx(ctx, tx)
	if err != nil {
		s.log.Error("conversation: standing route initialization failed", "module", "conversation", "cause", err.Error())
		return r, err
	}
	if err := tx.Commit(); err != nil {
		return r, err
	}
	s.log.Info("conversation: standing route resolved", "module", "conversation", "receipt", true,
		"initialized", initialized, "standing_route_id", r.RouteID, "route_revision", r.Revision,
		"standing_agent_id", r.Target.StandingAgentID, "conversation_id", r.Target.ConversationID,
		"head_id", r.Target.HeadID, "generation", r.Target.Generation)
	return r, nil
}

func ensureRouteTx(ctx context.Context, tx *ledger.WriteTx) (seam.StandingRoute, bool, error) {
	r, err := routeTx(ctx, tx)
	if err == nil {
		return r, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return r, false, err
	}
	rows, err := tx.Query(ctx, `SELECT conversation_id FROM conversations WHERE standing_agent_id=? ORDER BY conversation_id`, StandingAgentID)
	if err != nil {
		return r, false, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			break
		}
		ids = append(ids, id)
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil {
		return r, false, err
	}
	if len(ids) > 1 {
		return r, false, &StandingConflictError{StandingAgentID: StandingAgentID, ConversationIDs: ids}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err = tx.Exec(ctx, `INSERT OR IGNORE INTO standing_agents(standing_agent_id,created_at) VALUES(?,?)`, StandingAgentID, now); err != nil {
		return r, false, err
	}
	if len(ids) == 0 {
		c, e := createRootWithTitleSourceTx(ctx, tx, seam.OpaqueID(StandingAgentID), "Main", "pending")
		if e != nil {
			return r, false, e
		}
		ids = append(ids, string(c.ConversationID))
	}
	// A route cannot hide a missing/corrupt historical head.
	if _, err = coordinateTx(ctx, tx, seam.OpaqueID(ids[0])); err != nil {
		return r, false, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO standing_routes(standing_route_id,route_key,standing_agent_id,conversation_id,route_revision,created_at) VALUES(?,?,?,?,1,?)`, string(seam.NewOpaqueID()), StandingAgentID, StandingAgentID, ids[0], now)
	if err != nil {
		return r, false, err
	}
	if err = bumpCatalogRevisionTx(ctx, tx); err != nil {
		return r, false, err
	}
	r, err = routeTx(ctx, tx)
	return r, true, err
}

func createRootTx(ctx context.Context, tx *ledger.WriteTx, agent seam.OpaqueID, title string) (seam.ConversationCoordinate, error) {
	return createRootWithTitleSourceTx(ctx, tx, agent, title, "preserved")
}
