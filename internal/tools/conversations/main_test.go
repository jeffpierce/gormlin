package conversations

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type mainRouteProbe struct {
	read []seam.OpaqueID
}

func (p *mainRouteProbe) ReadAgentRoute(_ context.Context, agent seam.OpaqueID) (seam.StandingRoute, error) {
	p.read = append(p.read, agent)
	if agent == "agent:missing:main" {
		return seam.StandingRoute{}, seam.TypedError{Code: seam.CodeAgentUnavailable,
			UnderlyingCause: seam.UnderlyingCause{Type: "agent_route_missing"}}
	}
	return seam.StandingRoute{RouteID: "internal-route", Revision: 10, Target: seam.ConversationCoordinate{
		StandingAgentID: agent, ConversationID: "canonical-conversation", HeadID: "exact-head", Generation: 17,
	}}, nil
}

func TestConversationMainMountedRead(t *testing.T) {
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{
		StandingAgentID: "agent:caller:main",
		PermissionTier:  seam.ResolvedPermissionTier{Tier: seam.PermissionTierPlan},
	})
	routes := &mainRouteProbe{}
	registry := tools.NewRegistry()
	registry.MustMountFamily(tools.AgentsFamily, tools.Member{Prefix: "conversation_", Only: []string{"main"},
		Fields: []string{"standing_agent_id"}, Def: Definition(), Handler: Handler(Config{Lifetime: ctx, Routes: routes})})
	for _, tc := range []struct {
		name  string
		args  string
		agent seam.OpaqueID
	}{
		{"caller", `{"action":"conversation_main"}`, "agent:caller:main"},
		{"explicit", `{"action":"conversation_main","standing_agent_id":"agent:other:main"}`, "agent:other:main"},
		{"missing", `{"action":"conversation_main","standing_agent_id":"agent:missing:main"}`, "agent:missing:main"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := len(routes.read)
			result, err := registry.Run(ctx, tools.ToolCall{ID: tc.name, Name: "agents", Arguments: json.RawMessage(tc.args)})
			if err != nil || len(routes.read) != before+1 || routes.read[before] != tc.agent {
				t.Fatalf("want one exact route read for %s, got %v; result %s, err %v", tc.agent, routes.read[before:], result.Content, err)
			}
			if tc.name == "missing" {
				var failure seam.TypedError
				if !result.IsError || json.Unmarshal([]byte(result.Content), &failure) != nil ||
					failure.Code != seam.CodeAgentUnavailable || failure.UnderlyingCause.Type != "agent_route_missing" {
					t.Fatalf("want typed unavailable, got %+v", result)
				}
				return
			}
			want := `{"conversation_id":"canonical-conversation","standing_agent_id":"` + string(tc.agent) + `","head_id":"exact-head","generation":17}`
			if result.IsError || result.Content != want {
				t.Fatalf("want one coordinate %s, got %+v", want, result)
			}
		})
	}
}
