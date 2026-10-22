package message

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/contextbudget"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type contextBudgetTestStore struct {
	seam.MessageStore
	coordinate seam.ConversationCoordinate
}

func (s contextBudgetTestStore) ReadConversationCoordinate(_ context.Context, id seam.OpaqueID) (seam.ConversationCoordinate, error) {
	if id != s.coordinate.ConversationID {
		return seam.ConversationCoordinate{}, context.Canceled
	}
	return s.coordinate, nil
}

type contextBudgetTestAgents struct {
	seam.StandingAgentResolver
	definition *seam.StandingAgentDefinition
}

func (a contextBudgetTestAgents) ResolveStandingAgent(_ context.Context, _ seam.ConfigRevision, _ seam.OpaqueID) (*seam.StandingAgentDefinition, error) {
	return a.definition, nil
}

func TestContextBudgetProjectionTracksIdleAndAcceptedLifetime(t *testing.T) {
	window, max := int64(131072), int64(65536)
	agent := &seam.StandingAgentDefinition{StandingAgentID: "agent", Revision: 7, Digest: "digest", Enabled: true,
		ContextWindow: contextBudgetIntPointer(int(window)), MaxTokens: contextBudgetIntPointer(int(max))}
	store := contextBudgetTestStore{coordinate: seam.ConversationCoordinate{ConversationID: "conversation", StandingAgentID: "agent"}}
	reads := 0
	a := &Authority{store: store, standingAgents: contextBudgetTestAgents{definition: agent},
		readAdmissionConfig: func(context.Context) (seam.ConfigRevision, seam.GeneralSettings, error) {
			reads++
			return seam.ConfigRevisionString("168"), seam.GeneralSettings{MaxTokens: 65536,
				ContextCompaction: seam.DefaultContextCompactionSettings()}, nil
		}}
	target := seam.ContextWindowTarget{ConversationID: "conversation", Binding: &seam.BindingCoordinate{ModelBindingID: "binding",
		AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}}

	idle, err := a.ReadContextBudget(context.Background(), target)
	if err != nil || idle.Source != seam.ContextBudgetCurrent || idle.ConfigRevision.String() != "168" || idle.StandingAgentID != "agent" ||
		idle.RequestSettings.ContextWindowTokens == nil || *idle.RequestSettings.ContextWindowTokens != window {
		t.Fatalf("idle projection lost exact current settings: snapshot=%+v err=%v", idle, err)
	}

	acceptedSettings := &seam.ModelRequestSettings{MaxTokens: 65536, ContextWindowTokens: &window}
	op := &opState{conversationID: "conversation", operationID: "operation", standingAgentID: "agent",
		binding: *target.Binding, configRevision: seam.ConfigRevisionString("167"), requestSettings: acceptedSettings,
		generalSettings: seam.GeneralSettings{ContextCompaction: seam.DefaultContextCompactionSettings()}}
	a.inFlight = map[seam.OpaqueID]*opState{"operation": op}
	reads = 0
	active, err := a.ReadContextBudget(context.Background(), target)
	if err != nil || active.Source != seam.ContextBudgetAccepted || active.ConfigRevision.String() != "167" ||
		active.OperationID != "operation" || reads != 0 {
		t.Fatalf("active projection did not retain accepted settings after idle config changed: snapshot=%+v reads=%d err=%v", active, reads, err)
	}
	acceptedSettings.ContextWindowTokens = nil
	if active.RequestSettings.ContextWindowTokens == nil || *active.RequestSettings.ContextWindowTokens != window {
		t.Fatal("accepted projection was not detached from the mutable operation settings")
	}
}

func TestCurrentBudgetReprojectsHistoricalWindowAndKeepsUnknownWindowUnknown(t *testing.T) {
	window, input := int64(1_000_000), int64(35034)
	configured, max := int64(131072), int64(65536)
	snapshot := seam.ContextBudgetSnapshot{Source: seam.ContextBudgetCurrent, ConfigRevision: seam.ConfigRevisionString("168"),
		StandingAgentID: "agent", RequestSettings: &seam.ModelRequestSettings{MaxTokens: max, ContextWindowTokens: &configured},
		Compaction: seam.DefaultContextCompactionSettings()}
	observedAt := time.Now().UTC()
	m := seam.ContextWindowMeasurement{Status: "observed", Reason: "last_provider_request_historical",
		InputTokens: &input, WindowTokens: &window, ObservedAt: &observedAt}
	projected := contextbudget.ApplyContextBudget(m, snapshot)
	if projected.InputTokens != &input || projected.WindowTokens != &window || projected.UsableTokens == nil || *projected.UsableTokens != 65536 ||
		projected.ReserveTokens == nil || *projected.ReserveTokens != 65536 || projected.BudgetSource != seam.ContextBudgetCurrent {
		t.Fatalf("current budget did not reproject the retained provider evidence: %+v", projected)
	}
	unknown := seam.ContextWindowMeasurement{Status: "unknown", Reason: "model_window_unavailable", InputTokens: nil, WindowTokens: nil}
	projected = contextbudget.ApplyContextBudget(unknown, snapshot)
	if projected.Status != "unknown" || projected.WindowTokens != nil || projected.InputTokens != nil || projected.UsableTokens != nil || projected.ReserveTokens != nil {
		t.Fatalf("configured budget fabricated an observation without a provider window: %+v", projected)
	}
}

func contextBudgetIntPointer(value int) *int { return &value }
