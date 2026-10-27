package heartbeatruntime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/heartbeat"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Config is the host-owned authority set used by the scheduler. No provider
// client or page supplied URL belongs here.
type Config struct {
	Ledger        *ledger.Ledger // retained for the composition root; wave C removes it
	Store         *heartbeat.Store
	Conversations *conversation.Store
	Activity      seam.AgentActivityReader
	Configuration *config.Authority
	Endpoint      seam.SurfaceEndpoint
	Lifetime      context.Context
	Logger        *slog.Logger
}

type Prepared = seam.HeartbeatPrepared

// currentRevision is the live configuration revision, read from the
// configuration authority.
func (s *Service) currentRevision(ctx context.Context) (uint64, error) {
	snapshot, err := s.Configuration.Read(ctx)
	if err != nil {
		return 0, err
	}
	if snapshot.Revision == 0 {
		return 0, errors.New("heartbeat: active configuration revision is missing")
	}
	return snapshot.Revision, nil
}

func sameCoordinate(a, b seam.ConversationCoordinate) bool {
	return a.ConversationID == b.ConversationID && a.StandingAgentID == b.StandingAgentID && a.HeadID == b.HeadID && a.Generation == b.Generation
}

func (s *Service) qualifyTarget(ctx context.Context, prepared *config.PreparedStandingAgent, agent seam.OpaqueID, destination seam.ConversationCoordinate, expected uint64) error {
	if err := s.Conversations.ValidateEndpointTx(ctx, nil, s.Endpoint); err != nil {
		return err
	}
	revision, err := s.currentRevision(ctx)
	if err != nil {
		return err
	}
	if expected == 0 || expected != revision {
		return fmt.Errorf("heartbeat: configuration revision conflict")
	}
	if destination.StandingAgentID != agent {
		return errors.New("heartbeat: destination agent does not match schedule agent")
	}
	current, err := s.Conversations.ReadConversationCoordinateTx(ctx, nil, destination.ConversationID)
	if err != nil {
		return err
	}
	if !sameCoordinate(current, destination) {
		return errors.New("heartbeat: destination head is stale")
	}
	// Saved schedule route coordinates are retained as provenance only. The
	// inbox turn resolves the current conversation choice when it is dispatched.
	definition, err := s.Configuration.VerifyPreparedStandingAgentTx(ctx, nil, prepared)
	if err != nil {
		return err
	}
	if definition != nil && definition.StandingAgentID != agent {
		return errors.New("heartbeat: prepared standing agent does not match schedule agent")
	}
	if definition != nil && !definition.Enabled {
		return errors.New("heartbeat: standing agent is disabled")
	}
	return nil
}

func (s *Service) qualifySchedule(ctx context.Context, prepared *config.PreparedStandingAgent, agent seam.OpaqueID, destination seam.ConversationCoordinate, expected uint64) error {
	if err := s.qualifyTarget(ctx, prepared, agent, destination, expected); err != nil {
		return err
	}
	route, err := s.Conversations.ReadAgentRoute(ctx, agent)
	if err != nil {
		return fmt.Errorf("heartbeat: standing agent route is unavailable: %w", err)
	}
	if route.Target.ConversationID != destination.ConversationID {
		return errors.New("heartbeat: standing agent route does not own destination")
	}
	return nil
}
