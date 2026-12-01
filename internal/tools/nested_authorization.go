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
	decision := r.policy.Decide(ctx, nestedOrigin, family, action, resource)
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
	if refused := r.admitPermission(ctx, call, execution, origin, family, action, args, resource); refused != nil {
		return fmt.Errorf("%s", refused.Content)
	}
	return nil
}
