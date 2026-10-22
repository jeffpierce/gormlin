package heartbeatruntime

import (
	"context"
	"database/sql"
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
// client or page supplied URL belongs here; admission stays ledger-local.
type Config struct {
	Ledger        *ledger.Ledger
	Store         *heartbeat.Store
	Conversations *conversation.Store
	Activity      seam.AgentActivityReader
	Configuration *config.Authority
	Endpoint      seam.SurfaceEndpoint
	Lifetime      context.Context
	Logger        *slog.Logger
}

type Prepared = seam.HeartbeatPrepared

func (s *Service) currentRevision(ctx context.Context, tx *ledger.WriteTx) (uint64, error) {
	var revision uint64
	if err := tx.QueryRow(ctx, `SELECT revision FROM configuration_active WHERE singleton=1`).Scan(&revision); err != nil {
		return 0, err
	}
	if revision == 0 {
		return 0, errors.New("heartbeat: active configuration revision is missing")
	}
	return revision, nil
}

func sameCoordinate(a, b seam.ConversationCoordinate) bool {
	return a.ConversationID == b.ConversationID && a.StandingAgentID == b.StandingAgentID && a.HeadID == b.HeadID && a.Generation == b.Generation
}

func (s *Service) qualifyTargetTx(ctx context.Context, tx *ledger.WriteTx, prepared *config.PreparedStandingAgent, agent seam.OpaqueID, destination seam.ConversationCoordinate, expected uint64) error {
	if err := s.Conversations.ValidateEndpointTx(ctx, tx, s.Endpoint); err != nil {
		return err
	}
	revision, err := s.currentRevision(ctx, tx)
	if err != nil {
		return err
	}
	if expected == 0 || expected != revision {
		return fmt.Errorf("heartbeat: configuration revision conflict")
	}
	if destination.StandingAgentID != agent {
		return errors.New("heartbeat: destination agent does not match schedule agent")
	}
	current, err := s.Conversations.ReadConversationCoordinateTx(ctx, tx, destination.ConversationID)
	if err != nil {
		return err
	}
	if !sameCoordinate(current, destination) {
		return errors.New("heartbeat: destination head is stale")
	}
	// Saved schedule route coordinates are retained as provenance only. The
	// inbox turn resolves the current conversation choice when it is dispatched.
	definition, err := s.Configuration.VerifyPreparedStandingAgentTx(ctx, tx, prepared)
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

func (s *Service) qualifyScheduleTx(ctx context.Context, tx *ledger.WriteTx, prepared *config.PreparedStandingAgent, agent seam.OpaqueID, destination seam.ConversationCoordinate, expected uint64) error {
	if err := s.qualifyTargetTx(ctx, tx, prepared, agent, destination, expected); err != nil {
		return err
	}
	var owner, conversation string
	err := tx.QueryRow(ctx, `SELECT standing_agent_id,conversation_id FROM standing_routes WHERE route_key=?`, string(agent)).Scan(&owner, &conversation)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("heartbeat: standing agent route is unavailable")
	}
	if err != nil {
		return err
	}
	if owner != string(agent) || conversation != string(destination.ConversationID) {
		return errors.New("heartbeat: standing agent route does not own destination")
	}
	return nil
}

func (s *Service) Prepare(ctx context.Context, endpoint seam.SurfaceEndpoint, agent seam.OpaqueID) (Prepared, error) {
	var out Prepared
	if s == nil || s.Ledger == nil || s.Configuration == nil || s.Conversations == nil || endpoint.PrincipalID == "" || agent == "" {
		return out, errors.New("heartbeat: preparation authority is unavailable")
	}
	snapshot, err := s.Configuration.Read(ctx)
	if err != nil {
		return out, err
	}
	prepared, err := s.Configuration.PrepareStandingAgent(ctx, snapshot.Revision, agent)
	if err != nil {
		return out, err
	}
	tx, err := s.Ledger.BeginWrite(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if endpoint.PrincipalID != s.Endpoint.PrincipalID {
		return out, errors.New("heartbeat: endpoint principal mismatch")
	}
	if err = s.Conversations.ValidateEndpointTx(ctx, tx, endpoint); err != nil {
		return out, err
	}
	revision, err := s.currentRevision(ctx, tx)
	if err != nil {
		return out, err
	}
	if revision != snapshot.Revision {
		return out, errors.New("heartbeat: configuration changed during preparation")
	}
	definition, err := s.Configuration.VerifyPreparedStandingAgentTx(ctx, tx, prepared)
	if err != nil {
		return out, err
	}
	if definition != nil && definition.StandingAgentID != agent {
		return out, errors.New("heartbeat: prepared standing agent does not match requested agent")
	}
	if definition != nil && !definition.Enabled {
		return out, errors.New("heartbeat: standing agent is disabled")
	}
	var conversationID string
	if err = tx.QueryRow(ctx, `SELECT conversation_id FROM standing_routes WHERE route_key=?`, string(agent)).Scan(&conversationID); err != nil {
		return out, err
	}
	coordinate, err := s.Conversations.ReadConversationCoordinateTx(ctx, tx, seam.OpaqueID(conversationID))
	if err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	return Prepared{Destination: coordinate, ConfigRevision: revision}, nil
}

// PrepareExisting re-qualifies a saved schedule against the current head of
// that same conversation. It never consults a canonical Main route.
func (s *Service) PrepareExisting(ctx context.Context, endpoint seam.SurfaceEndpoint, scheduleID seam.OpaqueID) (Prepared, error) {
	var out Prepared
	if err := s.endpointAllowed(endpoint); err != nil {
		return out, err
	}
	schedule, err := s.Store.Read(ctx, endpoint.PrincipalID, scheduleID)
	if err != nil {
		return out, err
	}
	snapshot, err := s.Configuration.Read(ctx)
	if err != nil {
		return out, err
	}
	prepared, err := s.Configuration.PrepareStandingAgent(ctx, snapshot.Revision, schedule.StandingAgentID)
	if err != nil {
		return out, err
	}
	tx, err := s.Ledger.BeginWrite(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = s.Conversations.ValidateEndpointTx(ctx, tx, endpoint); err != nil {
		return out, err
	}
	current, err := s.Conversations.ReadConversationCoordinateTx(ctx, tx, schedule.Destination.ConversationID)
	if err != nil {
		return out, err
	}
	if current.StandingAgentID != schedule.StandingAgentID {
		return out, errors.New("heartbeat: saved conversation agent changed")
	}
	revision, err := s.currentRevision(ctx, tx)
	if err != nil {
		return out, err
	}
	if revision != snapshot.Revision {
		return out, errors.New("heartbeat: configuration changed during preparation")
	}
	definition, err := s.Configuration.VerifyPreparedStandingAgentTx(ctx, tx, prepared)
	if err != nil || (definition != nil && !definition.Enabled) {
		if err == nil {
			err = errors.New("heartbeat: standing agent is disabled")
		}
		return out, err
	}
	if definition != nil && definition.StandingAgentID != schedule.StandingAgentID {
		return out, errors.New("heartbeat: prepared standing agent does not match saved schedule")
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	return Prepared{Destination: current, Binding: schedule.Binding, RouteModel: schedule.RouteModel, ConfigRevision: revision}, nil
}
