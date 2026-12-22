package tools

import (
	"context"
	"encoding/json"
	"fmt"
)

func (r *Registry) authorizeNestedAction(ctx context.Context, outer ToolCall, execution ExecutionContext, origin Origin, roots []string, family, action string, args map[string]any) error {
	ctx = WithExecutionContext(ctx, execution)
	if denial := execution.roleToolRefusal(ctx, family, action); denial != "" {
		return fmt.Errorf("%s", denial)
	}
	resource := admissionResource(family, action, args, roots)
	nestedOrigin := origin
	nestedOrigin.ToolCallID = outer.ID
	decision := r.policy.Decide(boundaryDecides(ctx, family, action, args, resource), nestedOrigin, family, action, resource)
	if !decision.Allow {
		return fmt.Errorf("%s: %s", decision.Code, decision.Reason)
	}
	previewArgs := make(map[string]any, len(args)+1)
	for key, value := range args {
		previewArgs[key] = value
	}
	previewArgs["action"] = action
	encoded, err := json.Marshal(previewArgs)
	if err != nil {
		return fmt.Errorf("nested action arguments are invalid")
	}
	call := ToolCall{ID: outer.ID, Name: family, Arguments: encoded}
	// This is already running inside Registry.Run's admitted host call. An Ask
	// through EnterTool(wait=true) would wait for that same call to drain.
	// Park it while the operator decides, then restore its host-call fence.
	if execution.ParkForOperator != nil && execution.EnterTool != nil {
		enter := execution.EnterTool
		execution.EnterTool = func(waitCtx context.Context, id string, wait bool) (func(context.Context) error, error) {
			if wait {
				return execution.ParkForOperator(waitCtx, id)
			}
			return enter(waitCtx, id, false)
		}
	}
	if refused := r.admitPermission(ctx, call, execution, origin, family, action, args, resource, nil); refused != nil {
		return fmt.Errorf("%s", refused.Content)
	}
	return nil
}
