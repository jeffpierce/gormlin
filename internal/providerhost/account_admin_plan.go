package providerhost

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// accountUpdatePlan is one fully built account update: the provider command,
// the material step that must land before it (replace_key only) and how to
// undo that step if the command does not apply, what to do after it commits,
// and the notices the operator receives.
type accountUpdatePlan struct {
	command            provideractivation.ProviderCommand
	beforeApply        func(context.Context) error
	rollback           func(context.Context) (bool, error)
	settle             func()
	keySource          string
	notices            []seam.ProviderAccountNotice
	routeNotices       []seam.ProviderAccountRouteNotice
	removed            []removedSource
	keyVerified        bool
	keyCause           string
	modelCount         int
	routes             []string
	modelChangeCause   string
	modelsRemoved      int
	modelsAdded        int
	modelCountComplete bool
	modelCountCause    string
	probe              *seam.CompatProbeReport
}

// planAccountUpdate builds the next provider graph for one action against the
// snapshot it was given. It never mutates the snapshot it reads.
func (a *AccountAdmin) planAccountUpdate(ctx context.Context, snapshot config.Snapshot, request seam.ProviderAccountUpdate, secret []byte, endpoint seam.SurfaceEndpoint, observations ...*accountProbeObservation) (accountUpdatePlan, error) {
	var plan accountUpdatePlan
	state := snapshot.Config.Providers.DeepCopy()
	index := -1
	for i, account := range state.Desired.Accounts {
		if account.ID == request.AccountID {
			index = i
		}
	}
	if index < 0 {
		return plan, accountError(seam.CodeConfigConflict, "account_not_found")
	}
	for _, route := range state.Desired.Routes {
		if route.AccountID == request.AccountID {
			plan.routes = append(plan.routes, route.ID)
		}
	}
	switch request.Action {
	case seam.ProviderAccountDisable:
		state.Desired.Accounts[index].Enabled = false
		setAccountRoutesEnabled(&state.Desired, request.AccountID, false)
		plan.notices = clearAccountDefault(&state.Desired, request.AccountID)
		plan.modelChangeCause = "account_disabled"
		plan.modelsRemoved, plan.modelCountComplete, plan.modelCountCause = a.resources.countAccountModels(ctx, snapshot, snapshot.Config.Providers.Desired, request.AccountID)
	case seam.ProviderAccountEnable:
		state.Desired.Accounts[index].Enabled = true
		plan.routeNotices = setAccountRoutesEnabled(&state.Desired, request.AccountID, true)
		plan.modelChangeCause = "account_enabled"
		plan.modelsAdded, plan.modelCountComplete, plan.modelCountCause = a.resources.countAccountModels(ctx, snapshot, state.Desired, request.AccountID)
		for _, left := range plan.routeNotices {
			a.log.Info("provider account enable left a route disabled", "module", "config", "command_id", request.CommandID,
				"account_id", request.AccountID, "route_instance_id", left.RouteInstanceID, "cause", left.Cause)
		}
		if len(plan.routeNotices) > 0 {
			plan.notices = append(plan.notices, seam.AccountNoticeRoutesLeftDisabled)
		}
	case seam.ProviderAccountRemove:
		if err := a.refuseStandingAgentDefault(ctx, snapshot, state.Desired, request.AccountID); err != nil {
			return plan, err
		}
		removed := removeAccountGraph(&state, request.AccountID)
		plan.notices = removed.notices
		plan.modelChangeCause = "account_removed"
		plan.modelsRemoved, plan.modelCountComplete, plan.modelCountCause = a.resources.countAccountModels(ctx, snapshot, snapshot.Config.Providers.Desired, request.AccountID)
		effects, err := a.removedSourceEffects(ctx, snapshot, state, removed.sourceIDs)
		if err != nil {
			return plan, err
		}
		plan.removed = effects
	case seam.ProviderAccountProbe:
		return a.planProbe(ctx, snapshot, state, request, endpoint, plan, observations...)
	case seam.ProviderAccountSetPrice:
		pricePlan, err := a.planSetPrice(ctx, snapshot, state, request, endpoint)
		pricePlan.routes = plan.routes
		return pricePlan, err
	case seam.ProviderAccountReplaceKey:
		keyPlan, err := a.planReplaceKey(ctx, snapshot, state, request, secret, endpoint)
		keyPlan.routes = plan.routes
		return keyPlan, err
	}
	snapshot.Config.Providers = &state
	command, err := buildNormalizedCommand(ctx, snapshot, a.resources.Credentials, request.CommandID, "gui", &endpoint)
	if err != nil {
		return plan, a.candidateInvalid(request, state, err)
	}
	plan.command = command
	return plan, nil
}

// refuseStandingAgentDefault keeps a standing agent from silently losing the
// model it was told to use: removal of that account waits until the agent's
// default names another model. Disable is reversible, so it is allowed; the
// agent's turns are then refused with the account named as disabled
// (selection_explainer.go), never with a generic missing-binding message.
func (a *AccountAdmin) refuseStandingAgentDefault(ctx context.Context, snapshot config.Snapshot, desired providerconfig.Desired, accountID string) error {
	bindings := accountBindingIDs(desired, accountID)
	if len(bindings) == 0 {
		return nil
	}
	agents, refusals, err := a.config.ListStandingAgents(ctx)
	if err != nil || len(refusals) > 0 {
		return accountError(seam.CodeRouteUnavailable, "standing_agent_default_unavailable")
	}
	for _, definition := range agents {
		if bindings[string(definition.DefaultModelBindingID)] {
			a.log.Info("provider account removal refused: standing agent default", "module", "config", "account_id", accountID,
				"standing_agent_id", definition.StandingAgentID, "model_binding_id", definition.DefaultModelBindingID)
			return accountError(seam.CodeConfigConflict, "account_is_standing_agent_default")
		}
	}
	return nil
}
