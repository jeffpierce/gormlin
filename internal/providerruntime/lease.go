package providerruntime

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Acquire leases the active binding. observedRevision is the configuration
// revision the caller saw; it is not a precondition. The registry has one
// global revision counter, so any saved setting (a debug module, a thinking
// level) would otherwise refuse every in-flight lease. The binding, mode,
// credential-expiry and resource checks below are what protect the account
// that is billed, and they run against the active registry.
func (r *Registry) Acquire(ctx context.Context, observedRevision uint64, bindingID seam.OpaqueID, mode seam.ExecutionMode) (*Lease, error) {
	ctx = contextOrBackground(ctx)
	if err := r.takeGate(ctx); err != nil {
		return nil, err
	}
	defer r.releaseGate()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, runtimeError("ERR-RUNTIME-CLOSED", "registry is closed")
	}
	if r.pending != nil {
		return nil, runtimeError("ERR-RUNTIME-RECONCILING", "Gormlin is checking which provider settings were saved. Try again shortly.")
	}
	binding, ok := r.active[bindingID]
	if !ok {
		return nil, runtimeError("ERR-RUNTIME-BINDING-MISSING", "binding is not active")
	}
	if binding.Binding.ExecutionMode != mode {
		return nil, runtimeError("ERR-RUNTIME-MODE-MISMATCH", "requested mode does not match active binding")
	}
	if binding.CredentialExpiresAt != nil && !binding.CredentialExpiresAt.After(r.now()) {
		return nil, runtimeError("ERR-RUNTIME-CREDENTIAL-EXPIRED", "credential generation is expired")
	}
	state := r.activeResources[resourceKey(binding.Binding)]
	if state == nil || !state.active || state.status != resourceActive {
		return nil, runtimeError("ERR-RUNTIME-RESOURCE-UNAVAILABLE", "active route resource is unavailable")
	}
	if observedRevision != r.activeRevision && r.log != nil {
		r.log.Debug("provider lease taken on the active revision", "module", "providerruntime",
			"binding_id", bindingID, "observed_revision", observedRevision, "active_revision", r.activeRevision,
			"effect", "leased from the active registry; the older revision is only recorded")
	}
	state.leaseCount++
	return &Lease{registry: r, binding: copyBinding(binding), resource: state}, nil
}

// AcquireRoute leases one activated route without requiring any model binding.
// The caller supplies the account, route type and generation observed in the
// configuration authority; the runtime checks all of them before exposing the
// route's credential or discovery capability.
func (r *Registry) AcquireRoute(ctx context.Context, key ResourceKey,
	accountID, routeType seam.OpaqueID, credentialReference seam.CredentialReferenceID) (*RouteLease, error) {
	ctx = contextOrBackground(ctx)
	if err := r.recoverUnavailable(ctx, key.RouteInstanceID, accountID, routeType); err != nil {
		return nil, err
	}
	return r.acquireActiveRoute(ctx, nil, key, accountID, routeType, credentialReference)
}

// AcquireActiveRoute leases an already active route without invoking source
// recovery. Provider activation uses this while carrying an unchanged resource
// into a new configuration revision. observedRevision is the configuration
// revision the caller prepared from; like Acquire, it is recorded, never a
// precondition (one global counter: any saved setting would refuse it). The
// route identity and credential checks below decide.
func (r *Registry) AcquireActiveRoute(ctx context.Context, observedRevision uint64, key ResourceKey,
	accountID, routeType seam.OpaqueID, credentialReference seam.CredentialReferenceID) (*RouteLease, error) {
	return r.acquireActiveRoute(contextOrBackground(ctx), &observedRevision, key, accountID, routeType, credentialReference)
}

func (r *Registry) acquireActiveRoute(ctx context.Context, observedRevision *uint64, key ResourceKey,
	accountID, routeType seam.OpaqueID, credentialReference seam.CredentialReferenceID) (*RouteLease, error) {
	if err := r.takeGate(ctx); err != nil {
		return nil, err
	}
	defer r.releaseGate()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, runtimeError("ERR-RUNTIME-CLOSED", "registry is closed")
	}
	if r.pending != nil {
		return nil, runtimeError("ERR-RUNTIME-RECONCILING", "Gormlin is checking which provider settings were saved. Try again shortly.")
	}
	if observedRevision != nil && *observedRevision != r.activeRevision && r.log != nil {
		r.log.Debug("provider route lease taken on the active revision", "module", "providerruntime",
			"route_instance_id", key.RouteInstanceID, "route_generation", key.Generation,
			"observed_revision", *observedRevision, "active_revision", r.activeRevision,
			"effect", "leased from the active registry; the older revision is only recorded")
	}
	state := r.activeResources[key]
	if state == nil || !state.active || state.status != resourceActive {
		if row, ok := r.activeUnavailable[key.RouteInstanceID]; ok {
			if row.AccountID != accountID || row.RouteTypeID != routeType {
				return nil, runtimeError("ERR-RUNTIME-ROUTE-IDENTITY", "unavailable route belongs to another account or route type")
			}
			return nil, &Error{Code: "ERR-RUNTIME-ROUTE-UNAVAILABLE", Cause: row.Cause, Message: row.Message}
		}
		return nil, runtimeError("ERR-RUNTIME-RESOURCE-UNAVAILABLE", "route resource is not active")
	}
	if key.RouteInstanceID == "" || key.Generation < 1 || accountID == "" || routeType == "" ||
		state.accountID != accountID || state.routeTypeID != routeType {
		return nil, runtimeError("ERR-RUNTIME-ROUTE-IDENTITY", "route identity does not match active resource")
	}
	if credentialReference == "" || state.credentialReference != credentialReference || state.credential == nil ||
		state.credential.Generation() != state.credentialGeneration || state.credential.ReferenceID() != credentialReference {
		return nil, runtimeError("ERR-RUNTIME-ROUTE-CREDENTIAL", "route credential does not match active resource")
	}
	if state.credentialExpiresAt != nil && !state.credentialExpiresAt.After(r.now()) {
		return nil, runtimeError("ERR-RUNTIME-CREDENTIAL-EXPIRED", "credential generation is expired")
	}
	state.leaseCount++
	return &RouteLease{registry: r, resource: state}, nil
}

func (r *Registry) releaseRouteLease(lease *RouteLease, _ context.Context) {
	r.mu.Lock()
	state := lease.resource
	if state != nil && state.leaseCount > 0 {
		state.leaseCount--
	}
	var retire []*resourceState
	if state != nil && r.idleLocked(state) {
		retire = append(retire, state)
	}
	r.mu.Unlock()
	r.enqueueRetire(retire)
}

func (r *Registry) releaseLease(lease *Lease, _ context.Context) {
	r.mu.Lock()
	state := lease.resource
	if state != nil && state.leaseCount > 0 {
		state.leaseCount--
	}
	var retire []*resourceState
	if state != nil && r.idleLocked(state) {
		retire = append(retire, state)
	}
	r.mu.Unlock()
	r.enqueueRetire(retire)
}

func (r *Registry) Close() {
	if err := r.takeGate(context.Background()); err != nil {
		return
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		r.releaseGate()
		return
	}
	r.closed = true
	var retire []*resourceState
	for _, state := range r.activeResources {
		state.active = false
		if r.idleLocked(state) {
			retire = append(retire, state)
		}
	}
	for candidate := range r.candidates {
		retire = append(retire, r.abortLocked(candidate)...)
	}
	if r.pending != nil {
		retire = append(retire, r.abortLocked(r.pending.candidate)...)
		r.pending = nil
	}
	r.active = nil
	r.activeResources = nil
	r.activeUnavailable = nil
	r.raiseRouteChangeLocked()
	r.mu.Unlock()
	r.releaseGate()
	r.enqueueRetire(retire)
	r.signalRetire()
}
