package providerruntime

import (
	"context"
)

// PrepareRevision carries the active immutable binding set into a settings-only
// candidate. It does not resolve credentials or create resources. The expected
// revision fence is checked while the active set is captured; Prepare repeats
// the live admission checks before installing the candidate.
func (r *Registry) PrepareRevision(ctx context.Context, expectedRevision, newRevision uint64) (*Candidate, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if newRevision == 0 {
		return nil, runtimeError("ERR-RUNTIME-REVISION-INVALID", "new revision must be non-zero")
	}
	if newRevision <= expectedRevision {
		return nil, runtimeError("ERR-RUNTIME-REVISION-STALE", "new revision must advance expected revision")
	}

	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil, runtimeError("ERR-RUNTIME-CLOSED", "provider runtime is closed")
	}
	if r.pending != nil {
		r.mu.Unlock()
		return nil, runtimeError("ERR-RUNTIME-RECONCILING", "provider runtime has an unresolved activation")
	}
	if expectedRevision == 0 || r.activeRevision != expectedRevision {
		r.mu.Unlock()
		return nil, runtimeError("ERR-RUNTIME-REVISION-STALE", "expected revision is not active")
	}
	bindings := make([]PreparedBinding, 0, len(r.active))
	unavailable := copyUnavailable(r.activeUnavailable)
	for _, binding := range r.active {
		bindings = append(bindings, copyBinding(binding))
	}
	routes := make([]RouteResource, 0, len(r.activeResources))
	for key, resource := range r.activeResources {
		routes = append(routes, RouteResource{Key: key, AccountID: resource.accountID, RouteType: resource.routeTypeID,
			CredentialReference: resource.credentialReference, CredentialGeneration: resource.credentialGeneration,
			Credential: resource.credential, CredentialExpiresAt: resource.credentialExpiresAt, DiscoverModels: resource.discoverModels,
			AdapterForModel: resource.adapterForModel})
	}
	r.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	candidate, err := r.PrepareRoutes(newRevision, bindings, routes, nil)
	if err != nil {
		return nil, err
	}
	for _, row := range unavailable {
		if err := candidate.MarkUnavailable(row); err != nil {
			_ = r.Abort(context.Background(), candidate)
			return nil, err
		}
	}
	r.log.Debug("provider route availability carried", "module", "config", "component", "route-runtime", "revision", newRevision, "count", len(unavailable))
	return candidate, nil
}
