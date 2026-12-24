package conversations

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// ModelSetter saves the model and effort of a chat's next message.
type ModelSetter interface {
	SetConversationModelAndEffort(ctx context.Context, conversationID, by seam.OpaqueID, route seam.RouteModelIntent, effort string) error
}

// QualifyRouteModel checks a model choice against the saved accounts and routes.
type QualifyRouteModel func(context.Context, seam.ConfigRevision, seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError)

// Questions asks the operator and waits for the answer.
type Questions interface {
	Wait(ctx context.Context, id askuser.Identity, request askuser.Request) (askuser.Reply, error)
}

const setModelSchema = `{
  "type":"object","properties":{
    "route_model":{"type":"object","properties":{
      "account_id":{"type":"string"},"route_instance_id":{"type":"string"},
      "route_type_id":{"type":"string"},"route_generation":{"type":"integer"},
      "credential_reference_id":{"type":"string"},"credential_generation":{"type":"integer"},
      "configuration_revision":{"type":"integer"},"billing_lane_id":{"type":"string"},
      "vendor_model_id":{"type":"string"},"execution_mode":{"type":"string","enum":["ordinary","native_agent"]},
      "observation_id":{"type":"string"},"explicit_unverified":{"type":"boolean"}
    },"required":["account_id","route_instance_id","route_type_id","billing_lane_id",
      "vendor_model_id","execution_mode"],"additionalProperties":false},
    "effort":{"type":"string"}
  },"required":["route_model","effort"],"additionalProperties":false
}`

// SetModelMember is agents conversation_set_model.
func SetModelMember(store ModelSetter, qualify QualifyRouteModel, questions Questions) tools.Member {
	return tools.Member{Implicit: "conversation_set_model", Def: tools.ToolDefinition{
		Name: "conversation_set_model",
		Description: "Switch this conversation to another model and effort from its next message on; the reply you are writing finishes on the current one. " +
			"Do it when the operator asks: it works only in a turn their message started, not in a wake, and a model that is not on a flat plan is confirmed by them on a card first. Pass route_model from introspect action=list_models and effort, one of the levels list_models reports for that model (empty for the agent and Admin default). " +
			"The new model reads the whole conversation again at full price, and compacts it first if it does not fit its window: on a long chat, compact before you switch.",
		InputSchema: json.RawMessage(setModelSchema),
	}, Handler: setModelHandler(store, qualify, questions)}
}

func setModelHandler(store ModelSetter, qualify QualifyRouteModel, questions Questions) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		var p struct {
			RouteModel *seam.RouteModelIntent `json:"route_model"`
			Effort     *string                `json:"effort"`
		}
		if err := json.Unmarshal(call.Arguments, &p); err != nil || p.RouteModel == nil || p.Effort == nil {
			return errorResult("conversation_set_model needs route_model from introspect action=list_models and effort."), nil
		}
		exec := tools.ExecutionContextFrom(ctx)
		if exec.ConversationTarget.ConversationID == "" || exec.IsDelegatedConversation == nil {
			return errorResult("conversation_set_model works only in an agent's own conversation."), nil
		}
		// A worker that moves itself to a dearer model spends the operator's money on a seat its parent chose.
		delegated, err := exec.IsDelegatedConversation(ctx)
		if err != nil {
			return errorResult("The model was not changed: whether this is a worker's conversation could not be read: " + err.Error()), nil
		}
		if delegated {
			return errorResult("A worker's model is chosen by the agent that started it."), nil
		}
		// In a wake nobody is there to see that the chat moved to another model.
		if exec.HumanSourceMessageID == "" {
			return errorResult("The model was not changed: only a turn the operator's own message started can change it."), nil
		}
		chosen, payer, refusal := qualify(ctx, exec.ConfigRevision, *p.RouteModel)
		if refusal != nil {
			return errorResult("The model was not changed: " + refusal.Error()), nil
		}
		if err := seam.CheckRouteEffort(*p.Effort, &chosen); err != nil {
			return errorResult("The model was not changed: " + err.Error()), nil
		}
		// Only a flat plan cannot charge for the next message or wake. A host on this computer reads as free until
		// its catalog lists prices, and each dispatch reads that anew, so it is confirmed like a paid one.
		if payer.IntendedClass != seam.BillingClassSubscription || seam.PricedPerToken(payer.VendorID, payer.IntendedClass) {
			if err := confirmChargeableSwitch(ctx, exec, call.ID, questions, chosen.VendorModelID, *p.Effort, payer.AccountLabel); err != nil {
				return errorResult("The model was not changed: " + err.Error()), nil
			}
		}
		if err := store.SetConversationModelAndEffort(ctx, exec.ConversationTarget.ConversationID, exec.StandingAgentID, chosen.RouteModelIntent, *p.Effort); err != nil {
			return errorResult("The model was not changed: " + err.Error()), nil
		}
		return tools.TextResult(fmt.Sprintf("This conversation answers with %s at %s effort from the next message on.", chosen.VendorModelID, effortName(*p.Effort))), nil
	}
}

// confirmChargeableSwitch asks the operator about this one switch: its model,
// its effort and the account that pays. Only their Switch returns nil.
func confirmChargeableSwitch(ctx context.Context, exec tools.ExecutionContext, callID string, questions Questions, model, effort, account string) error {
	if questions == nil || exec.ParkForOperator == nil {
		return fmt.Errorf("it is not on a flat plan and the operator could not be asked")
	}
	resume, err := exec.ParkForOperator(ctx, callID)
	if err != nil {
		return fmt.Errorf("it is not on a flat plan and the operator could not be asked: %w", err)
	}
	reply, waitErr := questions.Wait(ctx, askuser.Identity{ConversationID: exec.ConversationTarget.ConversationID,
		OperationID: exec.OperationID, ToolCallID: callID + "#set-model"}, askuser.Request{
		Question: fmt.Sprintf("Switch this chat to %s at %s effort? %s is not a flat plan: it can charge per token, starting with this whole chat again.", model, effortName(effort), account),
		Options: []askuser.Option{{Label: "Switch", Description: "Only this switch, from the next message on."},
			{Label: "Keep the current model", Description: "Nothing changes."}}})
	if err := resume(ctx); err != nil {
		return err
	}
	if waitErr != nil {
		return waitErr
	}
	if reply.Outcome != askuser.OutcomeSelected || len(reply.Selected) != 1 || reply.Selected[0] != 0 {
		return fmt.Errorf("the operator kept the current model")
	}
	return nil
}

func effortName(effort string) string {
	if effort == "" {
		return "default"
	}
	return effort
}
