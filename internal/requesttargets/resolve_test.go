package requesttargets

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type topologyReader struct{ view seam.ProviderTopology }

func (s topologyReader) ReadProviderTopology(context.Context) (seam.ProviderTopology, error) {
	return s.view, nil
}

type inventoryReader struct {
	snapshot modeldiscovery.RouteSnapshot
	err      error
}

func (s inventoryReader) ReadRoute(_ context.Context, revision uint64, route modeldiscovery.RouteCoordinate) (modeldiscovery.RouteSnapshot, error) {
	if s.err != nil {
		return modeldiscovery.RouteSnapshot{}, s.err
	}
	out := s.snapshot
	out.RequestedConfigurationRevision, out.RequestedRoute = revision, route
	return out, nil
}

func configuredTarget() (*Authority, seam.ConfigView) {
	const revision = 7
	topology := seam.ProviderTopology{ConfigRevision: revision,
		Accounts:     []seam.ProviderTopologyAccount{{ID: "account", Label: "Main", Enabled: true}},
		BillingLanes: []seam.ProviderTopologyBillingLane{{ID: "lane", IntendedClass: "subscription"}},
		Routes:       []seam.ProviderTopologyRoute{{ID: "route", AccountID: "account", TypeID: "openai-api", CredentialID: "credential", BillingLaneID: "lane", Label: "OpenAI", Enabled: true, Generation: 2, Modes: []seam.ExecutionMode{seam.ExecutionModeOrdinary}}},
		Resources:    []seam.ProviderTopologyResource{{RouteID: "route", Generation: 2, Active: true}}}
	inventory := inventoryReader{snapshot: modeldiscovery.RouteSnapshot{Current: true,
		LastSuccess: &modeldiscovery.RouteObservation{Models: []seam.ProviderModel{{ID: "gpt-6-luna", DisplayName: "Luna"}}}}}
	return New(nil, topologyReader{topology}, inventory), seam.ConfigView{Revision: revision}
}

func TestZeroBindingCurrentTarget(t *testing.T) {
	a, config := configuredTarget()
	view := a.ResolveRequestTargets(context.Background(), config)
	if view.Completeness != "complete" || len(view.Targets) != 1 {
		t.Fatalf("view=%+v", view)
	}
	want := seam.RequestLimitScope{AccountID: "account", RouteInstanceID: "route", VendorModelID: "gpt-6-luna", ExecutionMode: seam.ExecutionModeOrdinary, BillingLaneID: "lane", IntendedClass: "subscription"}
	if view.Targets[0].Scope != want || !view.Targets[0].Observed {
		t.Fatalf("current target=%+v", view.Targets[0])
	}
}

func TestObservedEmptyInventoryIsComplete(t *testing.T) {
	a, config := configuredTarget()
	a.inventory = inventoryReader{snapshot: modeldiscovery.RouteSnapshot{Current: true,
		LastSuccess: &modeldiscovery.RouteObservation{Models: []seam.ProviderModel{}}}}
	view := a.ResolveRequestTargets(context.Background(), config)
	if view.Completeness != "complete" || view.Reason != "" || len(view.Targets) != 0 {
		t.Fatalf("observed empty inventory=%+v", view)
	}
}

func TestUnavailableInventoryRetainsRulesButNotFalseEmpty(t *testing.T) {
	a, config := configuredTarget()
	a.inventory = inventoryReader{err: errors.New("read failed")}
	view := a.ResolveRequestTargets(context.Background(), config)
	if view.Completeness != "partial" || view.Reason == "" || len(view.Targets) != 0 {
		t.Fatalf("unavailable inventory=%+v", view)
	}
}

func TestLegacyBindingRuleDoesNotCreateActiveBindingTarget(t *testing.T) {
	a, config := configuredTarget()
	legacy := seam.RequestLimitScope{AccountID: "account", RouteInstanceID: "route", ModelBindingID: "old-binding", BillingLaneID: "lane", IntendedClass: "subscription"}
	config.Rules = []seam.RequestLimitRule{{PolicyID: "policy", Scope: legacy}}
	view := a.ResolveRequestTargets(context.Background(), config)
	if view.Completeness != "complete" || len(view.Targets) != 1 || view.Targets[0].Scope.ModelBindingID != "" {
		t.Fatalf("binding-scoped rules must not create active targets: %+v", view)
	}
}

func TestAmbiguousLegacyRulesAreNotSilentlySelected(t *testing.T) {
	a, config := configuredTarget()
	for _, id := range []string{"old-one", "old-two"} {
		scope := seam.RequestLimitScope{AccountID: "account", RouteInstanceID: "route", ModelBindingID: id,
			BillingLaneID: "lane", IntendedClass: "subscription"}
		config.Rules = append(config.Rules, seam.RequestLimitRule{PolicyID: id, Scope: scope})
	}
	view := a.ResolveRequestTargets(context.Background(), config)
	if view.Completeness != "complete" || len(view.Targets) != 1 || view.Targets[0].Scope.ModelBindingID != "" {
		t.Fatalf("ambiguous legacy scopes must not create active targets: %+v", view)
	}
}
