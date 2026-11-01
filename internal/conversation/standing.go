package conversation

import (
	"context"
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
	if s.homes == nil {
		return seam.StandingRoute{}, errors.New("conversation: nil homes")
	}
	r, initialized, err := ensureRoute(ctx)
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

// ensureRoute resolves the Main route from the context hub's standing routes
// (settings.json "standing_routes", the one route store readStandingRoute also reads),
// creating the root conversation the first time.
func ensureRoute(ctx context.Context) (seam.StandingRoute, bool, error) {
	standingMu.Lock()
	defer standingMu.Unlock()
	var gone seam.OpaqueID
	if existing, err := hub.route(StandingAgentID); err == nil {
		r, routeErr := readStandingRoute(ctx)
		if routeErr == nil {
			return r, false, nil
		}
		var typed seam.TypedError
		if !errors.As(routeErr, &typed) || typed.Code != seam.CodeConversationMissing {
			return seam.StandingRoute{}, false, fmt.Errorf("conversation: standing route %s: %w", existing.id, routeErr)
		}
		// The routed transcript is not in this data root, so the route names
		// nothing: Main starts over exactly as on a first boot, and says so.
		gone = existing.conversation
	} else if !errors.Is(err, errNotFound) {
		return seam.StandingRoute{}, false, err
	}
	root, err := createRootWithTitleSource(ctx, seam.OpaqueID(StandingAgentID), "Main", "pending")
	if err != nil {
		return seam.StandingRoute{}, false, err
	}
	if _, _, err = hub.setRoute(StandingAgentID, root.ConversationID); err != nil {
		return seam.StandingRoute{}, false, err
	}
	if gone != "" {
		slog.Default().Info("conversation: standing route target missing; new Main started", "module", "conversation", "receipt", true,
			"standing_agent_id", StandingAgentID, "missing_conversation_id", gone, "conversation_id", root.ConversationID)
	}
	r, err := readStandingRoute(ctx)
	return r, true, err
}

func createRoot(ctx context.Context, agent seam.OpaqueID, title string) (seam.ConversationCoordinate, error) {
	return createRootWithTitleSource(ctx, agent, title, "preserved")
}
