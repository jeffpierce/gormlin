package conversation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/settingsfile"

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

// standingSection is this package's settings.json section: each standing
// agent's Main route and current conversation.
const standingSection = "standing_agents"

type standingRouteRecord struct {
	RouteID        seam.OpaqueID `json:"route_id"`
	ConversationID seam.OpaqueID `json:"conversation_id"`
	Revision       int64         `json:"revision"`
}

type standingSettings struct {
	Routes map[string]standingRouteRecord `json:"routes"`
}

var (
	standingMu   sync.Mutex
	standingFile *settingsfile.File // bound by EnsureStandingRoute
)

func (s *Store) EnsureStandingRoute(ctx context.Context) (seam.StandingRoute, error) {
	if s.ledger == nil {
		return seam.StandingRoute{}, errors.New("conversation: nil ledger")
	}
	standingMu.Lock()
	standingFile = s.ledger.Homes().Settings
	standingMu.Unlock()
	r, initialized, err := ensureRouteTx(ctx, nil)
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

// ensureRouteTx resolves the Main route from settings.json, creating the root
// conversation the first time. The tx parameter is unused (wave C removes it).
func ensureRouteTx(ctx context.Context, _ *ledger.WriteTx) (seam.StandingRoute, bool, error) {
	standingMu.Lock()
	defer standingMu.Unlock()
	if standingFile == nil {
		return seam.StandingRoute{}, false, errors.New("conversation: standing settings are not bound; call EnsureStandingRoute first")
	}
	var saved standingSettings
	if _, err := standingFile.Read(standingSection, &saved); err != nil {
		return seam.StandingRoute{}, false, fmt.Errorf("conversation: read %s settings: %w", standingSection, err)
	}
	if record, ok := saved.Routes[StandingAgentID]; ok {
		target, err := coordinateTx(ctx, nil, record.ConversationID)
		if err != nil {
			return seam.StandingRoute{}, false, fmt.Errorf("conversation: standing route %s names a missing conversation %s: %w", record.RouteID, record.ConversationID, err)
		}
		return seam.StandingRoute{RouteID: record.RouteID, RouteKey: StandingAgentID, Revision: record.Revision, Target: target}, false, nil
	}
	root, err := createRootWithTitleSourceTx(ctx, nil, seam.OpaqueID(StandingAgentID), "Main", "pending")
	if err != nil {
		return seam.StandingRoute{}, false, err
	}
	if saved.Routes == nil {
		saved.Routes = map[string]standingRouteRecord{}
	}
	record := standingRouteRecord{RouteID: seam.NewOpaqueID(), ConversationID: root.ConversationID, Revision: 1}
	saved.Routes[StandingAgentID] = record
	if err = standingFile.Write(standingSection, saved); err != nil {
		return seam.StandingRoute{}, false, fmt.Errorf("conversation: write %s settings: %w", standingSection, err)
	}
	return seam.StandingRoute{RouteID: record.RouteID, RouteKey: StandingAgentID, Revision: record.Revision, Target: root}, true, nil
}

func createRootTx(ctx context.Context, tx *ledger.WriteTx, agent seam.OpaqueID, title string) (seam.ConversationCoordinate, error) {
	return createRootWithTitleSourceTx(ctx, tx, agent, title, "preserved")
}
