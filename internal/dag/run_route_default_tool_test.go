package dag_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	toolsdag "github.com/jeffpierce/gormlin/internal/tools/dag"
)

func TestRegisteredDAGRunRouteDefault(t *testing.T) {
	ctx := context.Background()
	store, conversations, authority, endpoint, actor, parent := dag.RegisteredRouteDefaultFixture(t)
	registry := tools.NewRegistry()
	toolsdag.Register(registry, toolsdag.Config{
		Lifetime: ctx, Store: conversations, Control: store, Endpoint: endpoint, ReadConfig: authority.Read,
		QualifyRouteModel: func(_ context.Context, _ seam.ConfigRevision, selection seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
			intent, err := config.ResolveRouteModelIntent(authority.Current(), selection)
			if err != nil {
				t.Fatalf("qualify route %s: %v", selection.VendorModelID, err)
			}
			return seam.RouteModelCoordinate{RouteModelIntent: intent, ObservationProvenance: seam.RouteModelObservationUnavailable}, seam.UsageBindingMetadata{}, nil
		},
	})
	call := func(args any) tools.ToolResult {
		t.Helper()
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		id := string(seam.NewOpaqueID())
		conversation.RecordToolStarted(actor.OperationID, id)
		ctx := tools.WithExecutionContext(ctx, tools.ExecutionContext{
			OperationID: actor.OperationID, ToolCallID: id, StandingAgentID: actor.StandingAgentID,
			ConfigRevision: actor.ConfigRevision, AcceptedOrigin: &actor.Origin,
			PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull},
		})
		result, err := registry.Run(ctx, tools.ToolCall{ID: id, Name: "dag", Arguments: raw})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	task := func(key string) map[string]any {
		return map[string]any{"key": key, "standing_agent_id": seam.StandingAgentID, "instructions": "Record the route", "depends_on": []string{}}
	}
	runRoute := parent.RouteModelIntent
	runRoute.VendorModelID = "claude-sonnet-4-5"
	ownRoute := parent.RouteModelIntent
	ownRoute.VendorModelID = "claude-haiku-4-5"
	pool := map[string]string{"pool_id": "saved-pool"}
	pinned, binding, pooled := task("pinned"), task("binding"), task("pooled")
	pinned["route_model"] = ownRoute
	binding["model_binding_id"] = "explicit-binding"
	pooled["route_model"] = pool

	for _, tc := range []struct {
		name  string
		route any
		tasks []map[string]any
		want  map[string]string
	}{
		{"top-level only", runRoute, []map[string]any{task("first"), task("second")},
			map[string]string{"first": runRoute.VendorModelID, "second": runRoute.VendorModelID}},
		{"task overrides", runRoute, []map[string]any{task("inherited"), pinned, binding, pooled},
			map[string]string{"inherited": runRoute.VendorModelID, "pinned": ownRoute.VendorModelID, "binding": "binding:explicit-binding", "pooled": "pool:saved-pool"}},
		{"pool default", pool, []map[string]any{task("inherited"), pinned},
			map[string]string{"inherited": "pool:saved-pool", "pinned": ownRoute.VendorModelID}},
		{"conversation fallback", nil, []map[string]any{task("inherited")},
			map[string]string{"inherited": parent.VendorModelID}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := map[string]any{"action": "spec_submit", "title": tc.name, "tasks": tc.tasks}
			if tc.route != nil {
				args["route_model"] = tc.route
			}
			result := call(args)
			var receipt seam.DAGMutation
			if err := json.Unmarshal([]byte(result.Content), &receipt); result.IsError || err != nil || receipt.RunID == "" {
				t.Fatalf("submit: %s", result.Content)
			}
			result = call(map[string]any{"action": "status", "run_id": receipt.RunID, "detail": true})
			var snap seam.DAGSnapshot
			if err := json.Unmarshal([]byte(result.Content), &snap); result.IsError || err != nil || snap.Run == nil {
				t.Fatalf("status: %s", result.Content)
			}
			if snap.Run.ParentRouteModel == nil || !seam.SameRouteModelSelection(snap.Run.ParentRouteModel.RouteModelIntent, parent.RouteModelIntent) {
				t.Fatalf("parent route: got %+v, want %s", snap.Run.ParentRouteModel, parent.VendorModelID)
			}
			if len(snap.Run.Tasks) != len(tc.want) {
				t.Fatalf("saved %d tasks, want %d", len(snap.Run.Tasks), len(tc.want))
			}
			for _, saved := range snap.Run.Tasks {
				spec := saved.Spec
				got := "binding:" + string(spec.ModelBindingID)
				if spec.RouteModel != nil {
					got = spec.RouteModel.VendorModelID
					if spec.RouteModel.IsPool() {
						got = "pool:" + spec.RouteModel.PoolID
					} else {
						want := parent.RouteModelIntent
						want.VendorModelID = tc.want[spec.Key]
						if !seam.SameRouteModelSelection(spec.RouteModel.RouteModelIntent, want) {
							t.Errorf("task %s saved route %+v, want %+v", spec.Key, spec.RouteModel.RouteModelIntent, want)
						}
					}
				}
				if got != tc.want[spec.Key] {
					t.Errorf("task %s saved %s, want %s", spec.Key, got, tc.want[spec.Key])
				}
				t.Logf("run=%s task=%s selection=%s", receipt.RunID, spec.Key, got)
			}
		})
	}
	refused := call(map[string]any{"action": "status", "route_model": pool})
	if !refused.IsError || !strings.Contains(refused.Content, "field is not valid for status: route_model") {
		t.Fatalf("status should refuse route_model by name: %+v", refused)
	}
	t.Log(refused.Content)
}
