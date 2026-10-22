package providerhost

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *ModelAdmin) refuseReferencedRemoval(ctx context.Context, snapshot config.Snapshot, desired providerconfig.Desired, id seam.OpaqueID) error {
	if desired.Defaults.Conversation != nil && desired.Defaults.Conversation.BindingID == string(id) {
		return modelError(seam.CodeConfigConflict, "model_binding_is_conversation_default")
	}
	for _, policy := range desired.Fallbacks {
		if policy.From.BindingID == string(id) {
			return modelError(seam.CodeConfigConflict, "model_binding_is_fallback_source")
		}
		for _, step := range policy.Ordered {
			if step.Target.BindingID == string(id) {
				return modelError(seam.CodeConfigConflict, "model_binding_is_fallback_target")
			}
		}
	}
	for agentID := range snapshot.Config.StandingAgentRevisions {
		definition, err := a.config.ResolveStandingAgent(ctx, seam.ConfigRevisionInt(int64(snapshot.Revision)), seam.OpaqueID(agentID))
		if err != nil {
			return modelError(seam.CodeRouteUnavailable, "standing_agent_default_unavailable")
		}
		if definition != nil && definition.DefaultModelBindingID == id {
			return modelError(seam.CodeConfigConflict, "model_binding_is_standing_agent_default")
		}
	}
	return nil
}

func removeLastEnabledBindingAllowed(d providerconfig.Desired, targetID string) bool {
	var target *providerconfig.Binding
	for i := range d.Bindings {
		if d.Bindings[i].ID == targetID {
			target = &d.Bindings[i]
			break
		}
	}
	if target == nil {
		return false
	}
	if !target.Enabled {
		return true
	}
	enabled := 0
	for _, binding := range d.Bindings {
		if binding.RouteID == target.RouteID && binding.Enabled {
			enabled++
		}
	}
	return enabled > 1
}

func removeBinding(bindings []providerconfig.Binding, id string) []providerconfig.Binding {
	out := make([]providerconfig.Binding, 0, len(bindings)-1)
	for _, binding := range bindings {
		if binding.ID != id {
			out = append(out, binding)
		}
	}
	return out
}

func removeDisplayOrder(order []string, id string) []string {
	out := make([]string, 0, len(order))
	for _, bindingID := range order {
		if bindingID != id {
			out = append(out, bindingID)
		}
	}
	return out
}
