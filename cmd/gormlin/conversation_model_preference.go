package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type conversationModelPreferences struct {
	config    *config.Authority
	store     *conversation.Store
	inventory *modeldiscovery.Authority
	pools     *routing.Store
}

func (r conversationModelPreferences) ConversationAgentPreference(ctx context.Context, endpoint seam.SurfaceEndpoint, id seam.OpaqueID) (*seam.RouteModelIntent, error) {
	if r.config == nil || r.store == nil {
		return nil, fmt.Errorf("agent_preference_owner_unavailable")
	}
	base, err := r.store.ReadConversationModelChoice(ctx, endpoint, id, nil)
	if err != nil {
		return nil, err
	}
	// An explicit chat choice outranks the definition's model default.
	if base.Source == "saved" && base.RouteModel != nil {
		return nil, nil
	}
	coordinate, err := r.store.ReadConversationCoordinate(ctx, id)
	if err != nil {
		return nil, err
	}
	snapshot, err := r.config.Read(ctx)
	if err != nil {
		return nil, err
	}
	definition, err := r.config.ResolveStandingAgent(ctx, seam.ConfigRevisionInt(int64(snapshot.Revision)), coordinate.StandingAgentID)
	if err != nil || definition == nil || snapshot.Config.Providers == nil {
		return nil, err
	}
	desired := snapshot.Config.Providers.Desired
	// The historical preference already selected its account, payer and mode.
	if definition.DefaultModelBindingID != "" {
		for _, binding := range desired.Bindings {
			if binding.ID != string(definition.DefaultModelBindingID) {
				continue
			}
			for _, route := range desired.Routes {
				if route.ID == binding.RouteID {
					return preferenceIntent(snapshot, route, binding.VendorModelID, binding.Mode)
				}
			}
		}
		return nil, fmt.Errorf("agent_preference_route_missing")
	}
	if definition.Model == nil || *definition.Model == "" {
		return nil, nil
	}
	if name, isPool := strings.CutPrefix(*definition.Model, "pool:"); isPool {
		return r.poolPreference(ctx, name)
	}
	if base.RouteModel != nil {
		for _, route := range desired.Routes {
			if route.ID != string(base.RouteModel.RouteInstanceID) {
				continue
			}
			choice, err := preferenceIntent(snapshot, route, *definition.Model, base.RouteModel.ExecutionMode)
			if err != nil {
				return nil, err
			}
			if choice.AccountID != base.RouteModel.AccountID || choice.RouteTypeID != base.RouteModel.RouteTypeID ||
				choice.BillingLaneID != base.RouteModel.BillingLaneID {
				return nil, fmt.Errorf("agent_preference_chat_route_affinity_changed")
			}
			return choice, nil
		}
		return nil, fmt.Errorf("agent_preference_chat_route_missing")
	}
	return r.unscopedModelPreference(ctx, snapshot, *definition.Model)
}

// With no prior Chat route, resolve only an actually unique complete choice.
// Model inventory never chooses an account or route. Missing inventory cannot
// veto the sole configured account/route/payer/mode.
func (r conversationModelPreferences) unscopedModelPreference(ctx context.Context, snapshot config.Snapshot, model string) (*seam.RouteModelIntent, error) {
	desired := snapshot.Config.Providers.Desired
	var choices []*seam.RouteModelIntent
	for _, route := range desired.Routes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !route.Enabled {
			continue
		}
		_, modes, policyErr := providerconfig.EffectiveRoutePolicy(route, desired.Bindings)
		if policyErr != nil {
			continue
		}
		for _, mode := range modes {
			choice, choiceErr := preferenceIntent(snapshot, route, model, mode)
			if choiceErr != nil {
				continue
			}
			choices = append(choices, choice)
		}
	}
	if len(choices) == 1 {
		return choices[0], nil
	}
	if len(choices) == 0 {
		return nil, fmt.Errorf("agent_preference_route_unavailable")
	}
	return nil, fmt.Errorf("agent_preference_account_route_or_mode_ambiguous")
}

func preferenceIntent(snapshot config.Snapshot, route providerconfig.Route, model string, mode seam.ExecutionMode) (*seam.RouteModelIntent, error) {
	d := snapshot.Config.Providers.Desired
	accountEnabled, vendorEnabled, referenceEnabled := false, false, false
	for _, account := range d.Accounts {
		if account.ID == route.AccountID {
			accountEnabled = account.Enabled
			for _, vendor := range d.Vendors {
				if vendor.ID == account.VendorID {
					vendorEnabled = vendor.Enabled
				}
			}
		}
	}
	for _, ref := range d.Credentials {
		if ref.ID == route.CredentialID && ref.AccountID == route.AccountID {
			referenceEnabled = ref.Enabled
		}
	}
	if !route.Enabled || !accountEnabled || !vendorEnabled || !referenceEnabled {
		return nil, fmt.Errorf("agent_preference_route_disabled")
	}
	payer, modes, err := providerconfig.EffectiveRoutePolicy(route, d.Bindings)
	if err != nil {
		return nil, err
	}
	allowed := false
	for _, actual := range modes {
		allowed = allowed || actual == mode
	}
	if !allowed {
		return nil, fmt.Errorf("agent_preference_mode_unavailable")
	}
	choice := &seam.RouteModelIntent{AccountID: seam.OpaqueID(route.AccountID), RouteInstanceID: seam.OpaqueID(route.ID),
		RouteTypeID: seam.OpaqueID(route.TypeID), CredentialReference: seam.CredentialReferenceID(route.CredentialID),
		BillingLaneID: seam.OpaqueID(payer), VendorModelID: model, ExecutionMode: mode,
		ConfigurationRevision: snapshot.Revision, RouteGeneration: snapshot.Config.Providers.RouteGenerations[route.ID]}
	if !choice.SelectionComplete() {
		return nil, fmt.Errorf("agent_preference_choice_incomplete")
	}
	return choice, nil
}

// poolPreference resolves an agent definition's `model: pool:<name>` to a pool
// reference. A pool is a choice value, so it takes the agent-preference tier
// like any model; the host picks a member per message at send.
func (r conversationModelPreferences) poolPreference(ctx context.Context, name string) (*seam.RouteModelIntent, error) {
	if r.pools == nil {
		return nil, fmt.Errorf("agent_preference_pool_unavailable")
	}
	pools, err := r.pools.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, pool := range pools {
		if pool.Name == name {
			return &seam.RouteModelIntent{PoolID: pool.ID}, nil
		}
	}
	return nil, fmt.Errorf("agent_preference_pool_missing")
}
