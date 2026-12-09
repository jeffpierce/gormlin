package dag

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type createCapture struct {
	unusedDAGControl
	created []seam.DAGCreateCommand
}

func (c *createCapture) CreateDAG(_ context.Context, cmd seam.DAGCreateCommand) (seam.DAGMutation, error) {
	c.created = append(c.created, cmd)
	return seam.DAGMutation{}, nil
}

func route(model string) seam.RouteModelIntent {
	return seam.RouteModelIntent{AccountID: "acct", RouteInstanceID: "route", RouteTypeID: "type", BillingLaneID: "lane", VendorModelID: model, ExecutionMode: "ordinary"}
}

// A top-level route_model is the run default. A task's own route_model or
// model_binding_id overrides it; with neither, the conversation's model applies.
func TestSpecSubmitRunRouteModelIsTheTaskDefault(t *testing.T) {
	raw := `{"action":"spec_submit","title":"run","route_model":{"account_id":"acct","route_instance_id":"route","route_type_id":"type","billing_lane_id":"lane","vendor_model_id":"haiku","execution_mode":"ordinary"},"tasks":[
     {"key":"a","standing_agent_id":"agent:prime:main","instructions":"x","depends_on":[]},
     {"key":"b","standing_agent_id":"agent:prime:main","instructions":"x","depends_on":["a"],"route_model":{"account_id":"acct","route_instance_id":"route","route_type_id":"type","billing_lane_id":"lane","vendor_model_id":"sonnet","execution_mode":"ordinary"}},
     {"key":"c","standing_agent_id":"agent:prime:main","instructions":"x","depends_on":["a"],"model_binding_id":"binding-c"},
     {"key":"d","standing_agent_id":"agent:prime:main","instructions":"x","depends_on":["a"],"route_model":{"pool_id":"pool-d"}}]}`
	p, err := decode([]byte(raw))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	control := &createCapture{}
	var qualified []string
	cfg := Config{Control: control,
		ReadConfig: func(context.Context) (config.Snapshot, error) { return config.Snapshot{Revision: 7}, nil },
		QualifyRouteModel: func(_ context.Context, _ seam.ConfigRevision, intent seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
			qualified = append(qualified, intent.VendorModelID)
			return seam.RouteModelCoordinate{RouteModelIntent: intent, ObservationProvenance: seam.RouteModelObservationUnavailable}, seam.UsageBindingMetadata{}, nil
		}}
	opus := seam.RouteModelCoordinate{RouteModelIntent: route("opus")}
	if _, err := submit(context.Background(), cfg, tools.ToolCall{}, p, seam.LiveControlActor{}, seam.Accepted{SelectedRouteModel: &opus}); err != nil {
		t.Fatalf("submit: %v", err)
	}
	if len(control.created) != 1 {
		t.Fatalf("CreateDAG calls = %d, want 1", len(control.created))
	}
	tasks := control.created[0].Definition.Tasks
	model := func(i int) string {
		if tasks[i].RouteModel == nil {
			return ""
		}
		if tasks[i].RouteModel.IsPool() {
			return "pool:" + tasks[i].RouteModel.PoolID
		}
		return tasks[i].RouteModel.VendorModelID
	}
	if model(0) != "haiku" || model(1) != "sonnet" || model(3) != "pool:pool-d" {
		t.Fatalf("task models = %q %q %q, want haiku sonnet pool:pool-d", model(0), model(1), model(3))
	}
	if tasks[2].RouteModel != nil || tasks[2].ModelBindingID != "binding-c" {
		t.Fatalf("task c = route %v binding %q, want its own binding", tasks[2].RouteModel, tasks[2].ModelBindingID)
	}
	if got, _ := json.Marshal(qualified); string(got) != `["haiku","sonnet"]` {
		t.Fatalf("qualified = %s, want haiku then sonnet", got)
	}

	// Without a run default, a task with no route keeps the conversation's model.
	p.RouteModel = nil
	p.Tasks = p.Tasks[:1]
	if _, err := submit(context.Background(), cfg, tools.ToolCall{}, p, seam.LiveControlActor{}, seam.Accepted{SelectedRouteModel: &opus}); err != nil {
		t.Fatalf("submit without default: %v", err)
	}
	if got := control.created[1].Definition.Tasks[0].RouteModel; got == nil || got.VendorModelID != "opus" {
		t.Fatalf("task without default = %v, want the conversation's opus", got)
	}
}

// route_model is a spec_submit field only; other actions refuse it by name.
func TestRunRouteModelRefusedOutsideSpecSubmit(t *testing.T) {
	_, err := decode([]byte(`{"action":"status","route_model":{"pool_id":"p"}}`))
	if err == nil || err.Error() != "Jobs system field is not valid for status: route_model" {
		t.Fatalf("status with route_model err = %v", err)
	}
}
