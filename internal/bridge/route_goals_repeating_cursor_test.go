package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type repeatingCatalogStore struct {
	seam.ConversationCatalogStore
}

type unusedGoalAuthority struct{ seam.GoalAuthority }

type repeatingEfficiency struct{ seam.GoalEfficiencyAuthority }

type efficiencyConversationStore struct{ seam.ConversationCatalogStore }

func (efficiencyConversationStore) ReadConversationCoordinate(_ context.Context, id seam.OpaqueID) (seam.ConversationCoordinate, error) {
	return seam.ConversationCoordinate{ConversationID: id, StandingAgentID: "agent"}, nil
}

func (repeatingEfficiency) ReadHistory(context.Context, seam.GoalEfficiencyHistoryQuery) (seam.GoalEfficiencyHistoryReply, error) {
	return seam.GoalEfficiencyHistoryReply{NextCursor: "repeat"}, nil
}

func (repeatingCatalogStore) QueryConversations(context.Context, seam.ConversationCatalogQuery) (seam.ConversationCatalog, error) {
	cursor := "repeat"
	return seam.ConversationCatalog{NextCursor: &cursor}, nil
}

func TestGoalRouteLogsAndStopsRepeatingCatalogCursor(t *testing.T) {
	page := &startupPage{}
	lanes := NewLanes(nil)
	defer lanes.Close(context.Background())
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	deps := startupNormalDeps(lanes, &fakeAuthority{})
	deps.GoalAuthority = unusedGoalAuthority{}
	deps.Conversations = repeatingCatalogStore{}
	deps.Log = log
	raw, _ := json.Marshal(seam.GoalsRequest{ConversationID: "conversation", StandingAgentID: "agent"})
	r := &Router{ch: page, log: log}
	r.routeGoals(Envelope{Kind: KindQuery, SchemaVersion: SchemaGoalsRead, CorrelationID: "repeat-cursor", Payload: raw}, deps, log)
	reply := waitReply(t, page, "repeat-cursor")
	if message, _ := reply.Payload["message"].(string); strings.Contains(message, "repeating cursor") {
		t.Fatalf("internal pagination detail reached the caller: %#v", reply)
	}
	if !strings.Contains(logs.String(), "goal conversation scan stopped on repeating cursor") || !strings.Contains(logs.String(), "cause=repeating_cursor") || !strings.Contains(logs.String(), "receipt=true") {
		t.Fatalf("repeat cause missing from route log: %s", logs.String())
	}
}

func TestGoalEfficiencyScanLogsAndStopsRepeatingCursor(t *testing.T) {
	page := &startupPage{}
	lanes := NewLanes(nil)
	defer lanes.Close(context.Background())
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	deps := Deps{Endpoint: &seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal", HostID: "host"},
		Lanes: lanes, Conversations: efficiencyConversationStore{}, GoalAuthority: unusedGoalAuthority{}, GoalEfficiency: repeatingEfficiency{}, Log: log}
	request := seam.GoalEfficiencyAssessRequest{ConversationID: "conversation", StandingAgentID: "agent",
		Command: seam.GoalEfficiencyAssessCommand{SchemaVersion: SchemaGoalEfficiencyAssess, CommandID: "command", AcceptanceID: "acceptance"}}
	raw, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	r := &Router{ch: page, log: log}
	r.routeGoalEfficiency(Envelope{Kind: KindCommand, SchemaVersion: SchemaGoalEfficiencyAssess, CorrelationID: "repeat-efficiency", Payload: raw}, deps, log)
	reply := waitReply(t, page, "repeat-efficiency")
	if reply.Payload["message"] != "The goal efficiency operation could not be completed." || reply.Payload["code"] != string(seam.CodeConversationMissing) {
		t.Fatalf("efficiency route surfaced the cursor cause instead of its normal result: %#v", reply.Payload)
	}
	if !strings.Contains(logs.String(), "goal efficiency scan stopped on repeating cursor") || !strings.Contains(logs.String(), "cause=repeating_cursor") || !strings.Contains(logs.String(), "receipt=true") {
		t.Fatalf("efficiency repeat cause missing from route log: %s", logs.String())
	}
}
