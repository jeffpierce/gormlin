package conversations

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type setModelProbe struct {
	class  string
	answer int
	asked  []string
	saved  []string
}

func (p *setModelProbe) SetConversationModelAndEffort(_ context.Context, id, _ seam.OpaqueID, route seam.RouteModelIntent, effort string) error {
	p.saved = append(p.saved, string(id)+" "+route.VendorModelID+" "+effort)
	return nil
}

func (p *setModelProbe) qualify(_ context.Context, _ seam.ConfigRevision, route seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
	return seam.RouteModelCoordinate{RouteModelIntent: route}, seam.UsageBindingMetadata{VendorID: "VENDOR-OPENAI", AccountLabel: "Work key", IntendedClass: p.class}, nil
}

func (p *setModelProbe) Wait(_ context.Context, _ askuser.Identity, request askuser.Request) (askuser.Reply, error) {
	p.asked = append(p.asked, request.Question)
	return askuser.Reply{Outcome: askuser.OutcomeSelected, Selected: []int{p.answer}}, nil
}

// A switch charges nobody who did not agree to it: a wake and a worker cannot
// switch, and a model that is not on a flat plan is saved only after its own card.
func TestSetModelNeedsTheOperator(t *testing.T) {
	const asks = "Switch this chat to big at high effort? Work key is not a flat plan: it can charge per token, starting with this whole chat again."
	for _, tc := range []struct {
		name          string
		human, worker bool
		class         string
		answer        int
		asked, saved  int
	}{
		{"on the plan", true, false, seam.BillingClassSubscription, 0, 0, 1},
		{"paid, allowed", true, false, seam.BillingClassMeteredAPI, 0, 1, 1},
		{"paid, kept", true, false, seam.BillingClassMeteredAPI, 1, 1, 0},
		{"free now, kept", true, false, seam.BillingClassLocal, 1, 1, 0},
		{"wake", false, false, seam.BillingClassSubscription, 0, 0, 0},
		{"worker", true, true, seam.BillingClassSubscription, 0, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probe := &setModelProbe{class: tc.class, answer: tc.answer}
			exec := tools.ExecutionContext{OperationID: "op", ConversationTarget: seam.ConversationCoordinate{ConversationID: "chat"},
				IsDelegatedConversation: func(context.Context) (bool, error) { return tc.worker, nil },
				ParkForOperator: func(context.Context, string) (func(context.Context) error, error) {
					return func(context.Context) error { return nil }, nil
				}}
			if tc.human {
				exec.HumanSourceMessageID = "message"
			}
			result, err := setModelHandler(probe, probe.qualify, probe)(tools.WithExecutionContext(context.Background(), exec),
				tools.ToolCall{ID: "call", Arguments: json.RawMessage(`{"route_model":{"vendor_model_id":"big"},"effort":"high"}`)})
			if err != nil || len(probe.asked) != tc.asked || len(probe.saved) != tc.saved || result.IsError != (tc.saved == 0) {
				t.Fatalf("asked %q, saved %q, result %+v, err %v", probe.asked, probe.saved, result, err)
			}
			if tc.asked == 1 && probe.asked[0] != asks {
				t.Fatalf("card says %q", probe.asked[0])
			}
			if tc.saved == 1 && probe.saved[0] != "chat big high" {
				t.Fatalf("saved %q", probe.saved[0])
			}
		})
	}
}
