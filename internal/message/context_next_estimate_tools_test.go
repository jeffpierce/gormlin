package message

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type toolEstimateStore struct {
	*fakeStore
	main  seam.Conversation
	reads int
}

func (s *toolEstimateStore) EnsureStandingMain(context.Context) (seam.Conversation, error) {
	return s.main, nil
}

func (s *toolEstimateStore) ReadConversationCoordinate(context.Context, seam.OpaqueID) (seam.ConversationCoordinate, error) {
	return seam.ConversationCoordinate{ConversationID: s.main.ConversationID, StandingAgentID: s.main.StandingAgentID}, nil
}

func (s *toolEstimateStore) LoadTranscript(context.Context, seam.OpaqueID) (seam.Transcript, error) {
	s.reads++
	return seam.Transcript{Conversation: s.main}, nil
}

// The same ordinary-mode projection must work regardless of which model is
// listed first. Only the small Ollama route will leave the catalog out.
func TestEstimateAndStartWindowsCountDeliveredTools(t *testing.T) {
	ctx := context.Background()
	store := &toolEstimateStore{fakeStore: newFakeStore(), main: seam.Conversation{ConversationID: "main", StandingAgentID: seam.StandingAgentID}}
	registry := tools.NewRegistry()
	registry.Register(tools.ToolDefinition{Name: "fs", Description: strings.Repeat("x", 42000), InputSchema: []byte(`{"type":"object"}`)}, nil)
	catalog := seam.EstimateToolDefinitionTokens(copiedHostDefinitions(registry))
	revision := seam.ConfigRevisionString("revision-1")
	a := &Authority{store: store, toolRegistry: registry, log: slog.Default(), configRevision: revision,
		readAdmissionConfig: func(context.Context) (seam.ConfigRevision, seam.GeneralSettings, error) {
			return revision, seam.GeneralSettings{DefaultPermissionTier: seam.PermissionTierFull}, nil
		},
		readRouteModelChoice: func(_ context.Context, _ seam.ConfigRevision, route seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
			return seam.RouteModelCoordinate{RouteModelIntent: route}, seam.UsageBindingMetadata{}, nil
		},
		readModelWindow: func(_ context.Context, route seam.RouteModelCoordinate) (*seam.UsageModelWindow, string) {
			if route.VendorModelID == "large" {
				return &seam.UsageModelWindow{InputTokenLimit: 65536}, ""
			}
			return &seam.UsageModelWindow{InputTokenLimit: 8192}, ""
		},
	}
	small := seam.RouteModelIntent{AccountID: "account", RouteTypeID: providerconfig.RouteTypeOllamaLocalProxy,
		ExecutionMode: seam.ExecutionModeOrdinary, VendorModelID: "small"}
	large, other, native := small, small, small
	large.VendorModelID = "large"
	other.RouteTypeID = providerconfig.RouteTypeOpenAIAPIHTTP
	native.RouteTypeID, native.ExecutionMode = providerconfig.RouteTypeOpenAISubscriptionAppServer, seam.ExecutionModeNativeAgent
	counts := map[seam.RouteModelIntent]int64{}
	for _, route := range []seam.RouteModelIntent{small, large, other, native} {
		estimate, err := a.EstimateNextRequest(ctx, seam.ContextWindowTarget{ConversationID: store.main.ConversationID, RouteModel: &route})
		if err != nil {
			t.Fatal(err)
		}
		want := catalog
		if route == small {
			want = 0
		}
		if estimate.ToolTokens != want || estimate.InputTokens <= want {
			t.Fatalf("%s %s: got %d input, %d tools, want %d tools", route.RouteTypeID, route.VendorModelID, estimate.InputTokens, estimate.ToolTokens, want)
		}
		t.Logf("%s %s: %d input, %d tool tokens", route.RouteTypeID, route.VendorModelID, estimate.InputTokens, estimate.ToolTokens)
		counts[route] = estimate.InputTokens
	}
	for _, routes := range [][]seam.RouteModelIntent{{small, other, large}, {large, other, small}} {
		store.reads = 0
		rows := a.StartWindows(ctx, routes)
		if store.reads != 1 || len(rows) != len(routes) {
			t.Fatalf("%d transcript reads, %d rows", store.reads, len(rows))
		}
		for i, row := range rows {
			// The cached guide's separate rounding can shift the total by one.
			if delta := row.StartTokens - counts[routes[i]]; row.Unknown != "" || delta < -1 || delta > 1 || row.ForcesCompaction != (routes[i] == other) {
				t.Fatalf("%s: start %+v, meter %d", routes[i].RouteTypeID, row, counts[routes[i]])
			}
		}
	}
}
