package conversation

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/homes"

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
func EnsureStandingMain(ctx context.Context, l *homes.Homes, log *slog.Logger) (Standing, error) {
	r, err := NewStore(l, log).EnsureStandingRoute(ctx)
	return Standing{StandingAgentID: string(r.Target.StandingAgentID), ConversationID: string(r.Target.ConversationID), HeadID: string(r.Target.HeadID), Generation: int64(r.Target.Generation)}, err
}

// standingMu serializes first-time creation of the Main conversation.
var standingMu sync.Mutex

func (s *Store) EnsureStandingRoute(ctx context.Context) (seam.StandingRoute, error) {
	if s.ledger == nil {
		return seam.StandingRoute{}, errors.New("conversation: nil ledger")
	}
	r, initialized, err := ensureRouteTx(ctx)
	if err != nil {
		s.log.Error("conversation: standing route initialization failed", "module", "conversation", "cause", err.Error())
		return r, err
	}
	s.log.Info("conversation: standing route resolved", "module", "conversation", "receipt", true,
		"initialized", initialized, "standing_route_id", r.RouteID, "route_revision", r.Revision,
		"standing_agent_id", r.Target.StandingAgentID, "conversation_id", r.Target.ConversationID,
		"head_id", r.Target.HeadID, "generation", r.Target.Generation)
	return r, nil
}

// ensureRouteTx resolves the Main route from the context hub's standing routes
// (settings.json "standing_routes", the one route store routeTx also reads),
// creating the root conversation the first time.
func ensureRouteTx(ctx context.Context) (seam.StandingRoute, bool, error) {
	standingMu.Lock()
	defer standingMu.Unlock()
	if existing, err := hub.route(StandingAgentID); err == nil {
		r, routeErr := routeTx(ctx)
		if routeErr != nil {
			return seam.StandingRoute{}, false, fmt.Errorf("conversation: standing route %s names a missing conversation %s: %w", existing.id, existing.conversation, routeErr)
		}
		return r, false, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return seam.StandingRoute{}, false, err
	}
	root, err := createRootWithTitleSourceTx(ctx, seam.OpaqueID(StandingAgentID), "Main", "pending")
	if err != nil {
		return seam.StandingRoute{}, false, err
	}
	if _, _, err = hub.setRoute(StandingAgentID, root.ConversationID); err != nil {
		return seam.StandingRoute{}, false, err
	}
	r, err := routeTx(ctx)
	return r, true, err
}

func createRootTx(ctx context.Context, agent seam.OpaqueID, title string) (seam.ConversationCoordinate, error) {
	return createRootWithTitleSourceTx(ctx, agent, title, "preserved")
}
