package providerruntime

import (
	"context"
)

func (r *Registry) Prepare(revision uint64, bindings []PreparedBinding, owners []ResourceOwner) (*Candidate, error) {
	routes := make([]RouteResource, 0, len(bindings))
	seen := map[ResourceKey]bool{}
	for _, binding := range bindings {
		key := resourceKey(binding.Binding)
		if seen[key] {
			continue
		}
		seen[key] = true
		routes = append(routes, RouteResource{Key: key, AccountID: binding.Binding.AccountID, RouteType: binding.Binding.RouteTypeID})
	}
	return r.PrepareRoutes(revision, bindings, routes, owners)
}

// PrepareRoutes admits owned route resources even when no model binding exists.
func (r *Registry) PrepareRoutes(revision uint64, bindings []PreparedBinding, routes []RouteResource, owners []ResourceOwner) (*Candidate, error) {
	if revision == 0 {
		return nil, runtimeError("ERR-RUNTIME-REVISION-INVALID", "candidate revision must be positive")
	}
	copied, err := copyBindingMap(bindings)
	if err != nil {
		return nil, err
	}
	needed := make(map[ResourceKey]struct{}, len(copied)+len(routes))
	identities := make(map[ResourceKey]routeIdentity, len(copied)+len(routes))
	routeViews := make(map[ResourceKey]RouteResource, len(routes))
	for _, route := range routes {
		if route.Key.RouteInstanceID == "" || route.Key.Generation < 1 || route.AccountID == "" || route.RouteType == "" {
			return nil, runtimeError("ERR-RUNTIME-ROUTE-IDENTITY", "route resource identity is incomplete")
		}
		if _, duplicate := routeViews[route.Key]; duplicate {
			return nil, runtimeError("ERR-RUNTIME-ROUTE-DUPLICATE", "route resource identity is repeated")
		}
		if prior, exists := identities[route.Key]; exists && (prior.account != route.AccountID || prior.routeType != route.RouteType) {
			return nil, runtimeError("ERR-RUNTIME-ROUTE-IDENTITY", "route resource identity conflicts")
		}
		needed[route.Key] = struct{}{}
		identities[route.Key] = routeIdentity{account: route.AccountID, routeType: route.RouteType}
		if route.Credential != nil && (route.CredentialReference == "" || route.CredentialGeneration < 1 ||
			route.Credential.ReferenceID() != route.CredentialReference || route.Credential.Generation() != route.CredentialGeneration) {
			return nil, runtimeError("ERR-RUNTIME-ROUTE-CREDENTIAL", "route credential identity conflicts")
		}
		routeViews[route.Key] = route
	}
	for _, b := range copied {
		key := resourceKey(b.Binding)
		identity := routeIdentity{account: b.Binding.AccountID, routeType: b.Binding.RouteTypeID}
		if prior, exists := identities[key]; exists && (prior.account != identity.account || prior.routeType != identity.routeType) {
			return nil, runtimeError("ERR-RUNTIME-ROUTE-IDENTITY", "binding conflicts with route resource identity")
		}
		needed[key] = struct{}{}
		identities[key] = identity
	}
	ownerMap := make(map[ResourceKey]ResourceOwner, len(owners))
	for _, owner := range owners {
		if owner.Close == nil {
			return nil, runtimeError("ERR-RUNTIME-OWNER-CLOSE-MISSING", "resource owner must provide an explicit closer")
		}
		if _, exists := ownerMap[owner.Key]; exists {
			return nil, runtimeError("ERR-RUNTIME-OWNER-DUPLICATE", "resource owner key is repeated")
		}
		ownerMap[owner.Key] = owner
	}
	for key := range ownerMap {
		if _, ok := needed[key]; !ok {
			return nil, runtimeError("ERR-RUNTIME-OWNER-UNREFERENCED", "resource owner is not referenced by a route or binding")
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, runtimeError("ERR-RUNTIME-CLOSED", "registry is closed")
	}
	if r.pending != nil {
		return nil, runtimeError("ERR-RUNTIME-RECONCILING", "Gormlin is checking which provider settings were saved. Try again shortly.")
	}
	candidateResources := make(map[ResourceKey]*resourceState, len(needed))
	for key := range needed {
		identity := identities[key]
		existing, exists := r.resources[key]
		if exists {
			if existing.accountID != identity.account || existing.routeTypeID != identity.routeType {
				return nil, runtimeError("ERR-RUNTIME-ROUTE-IDENTITY", "resource key is bound to another account or route type")
			}
			if _, hasOwner := ownerMap[key]; hasOwner {
				return nil, runtimeError("ERR-RUNTIME-OWNER-CONFLICT", "resource key already has an owner")
			}
			if existing.status != resourceActive {
				return nil, runtimeError("ERR-RUNTIME-RESOURCE-FENCED", "resource retirement is already in progress")
			}
			if view, ok := routeViews[key]; ok && view.Credential != nil &&
				(existing.credentialReference != view.CredentialReference || existing.credentialGeneration != view.CredentialGeneration) {
				return nil, runtimeError("ERR-RUNTIME-ROUTE-CREDENTIAL", "route credential changed without generation advance")
			}
			continue
		}
		if high, known := r.routeFences[key.RouteInstanceID]; known && key.Generation <= high {
			return nil, runtimeError("ERR-RUNTIME-RESOURCE-FENCED", "retired resource key cannot be reused")
		}
		if _, hasOwner := ownerMap[key]; !hasOwner {
			return nil, runtimeError("ERR-RUNTIME-OWNER-MISSING", "new route key requires an explicit owner")
		}
	}
	for key := range needed {
		state, exists := r.resources[key]
		if !exists {
			identity := identities[key]
			state = &resourceState{key: key, owner: ownerMap[key], accountID: identity.account, routeTypeID: identity.routeType, status: resourceActive}
			if view, ok := routeViews[key]; ok {
				state.credentialReference, state.credentialGeneration = view.CredentialReference, view.CredentialGeneration
				state.credential, state.discoverModels = view.Credential, view.DiscoverModels
				state.adapterForModel = view.AdapterForModel
				if view.CredentialExpiresAt != nil {
					expiry := *view.CredentialExpiresAt
					state.credentialExpiresAt = &expiry
				}
			}
			r.resources[key] = state
			if high := r.routeFences[key.RouteInstanceID]; key.Generation > high {
				r.routeFences[key.RouteInstanceID] = key.Generation
			}
		}
		state.candidatePins++
		candidateResources[key] = state
	}
	c := &Candidate{registry: r, revision: revision, bindings: copied, resources: candidateResources, state: candidatePrepared}
	r.candidates[c] = struct{}{}
	r.log.Info("provider runtime candidate prepared", "module", "config", "component", "route-runtime", "revision", revision, "candidate_count", len(r.candidates), "resource_count", len(r.resources))
	return c, nil
}

func (r *Registry) Abort(ctx context.Context, candidate *Candidate) error {
	if candidate == nil {
		return nil
	}
	r.mu.Lock()
	if candidate.registry != r {
		r.mu.Unlock()
		return runtimeError("ERR-RUNTIME-CANDIDATE-OWNER", "candidate belongs to another registry")
	}
	switch candidate.state {
	case candidateAborted:
		r.mu.Unlock()
		return nil
	case candidateConsumed:
		r.mu.Unlock()
		return runtimeError("ERR-RUNTIME-CANDIDATE-CONSUMED", "candidate was already activated")
	case candidatePending, candidateActivating:
		r.mu.Unlock()
		return runtimeError("ERR-RUNTIME-CANDIDATE-HELD", "candidate is part of an unresolved publication")
	}
	candidate.state = candidateAborted
	delete(r.candidates, candidate)
	var retire []*resourceState
	for _, state := range candidate.resources {
		state.candidatePins--
		if r.idleLocked(state) {
			retire = append(retire, state)
		}
	}
	r.mu.Unlock()
	r.enqueueRetire(retire)
	return nil
}

func (r *Registry) idleLocked(state *resourceState) bool {
	return !state.active && state.candidatePins == 0 && state.leaseCount == 0 && state.status == resourceActive
}
