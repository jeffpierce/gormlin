package modeldiscovery

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Read only consults value-only runtime diagnostics and the in-process inventory. It
// does not acquire leases, resolve credentials, repair state, or refresh models.
func (a *Authority) Read(ctx context.Context, exactBinding seam.BindingCoordinate) (Snapshot, error) {
	out := Snapshot{RequestedBinding: exactBinding, Stale: true}
	if ctx == nil {
		ctx = context.Background()
	}
	if a == nil || a.db == nil || a.runtime == nil {
		return out, &Error{Cause: "authority_unavailable"}
	}
	if !validBinding(exactBinding) {
		return out, &Error{Cause: "invalid_binding"}
	}
	diagnostic := a.runtime.Diagnostics()
	out.ObservedConfigurationRevision = diagnostic.ActiveRevision
	key := ""
	for _, b := range diagnostic.Bindings {
		if b.Binding != exactBinding {
			continue
		}
		o := Observation{Binding: b.Binding}
		setCredential(&o, b)
		key = scopeKey(o)
		out.Current = !diagnostic.Held && !diagnostic.Closed
		break
	}
	a.mu.Lock()
	activeFlight, busy := a.flights[exactBinding.RouteInstanceID]
	a.mu.Unlock()
	out.Refreshing = busy && activeFlight.Binding.AccountID == exactBinding.AccountID &&
		activeFlight.Binding.RouteTypeID == exactBinding.RouteTypeID && activeFlight.Binding.RouteGeneration == exactBinding.RouteGeneration
	m := &a.mem
	m.mu.Lock()
	var sc *bindingScope
	if key != "" {
		sc = m.bindingScopes()[key]
	} else {
		// A historical coordinate has no active credential to resolve. Choose its
		// most recently observed credential scope, never any newer route generation.
		for _, candidate := range m.bindingScopes() {
			b := candidate.binding
			if b.RouteInstanceID != exactBinding.RouteInstanceID || b.AccountID != exactBinding.AccountID ||
				b.RouteTypeID != exactBinding.RouteTypeID || b.RouteGeneration != exactBinding.RouteGeneration {
				continue
			}
			if sc == nil || candidate.seq > sc.seq {
				sc = candidate
			}
		}
	}
	if sc == nil || sc.latest == nil {
		m.mu.Unlock()
		return out, nil
	}
	out.LatestAttempt = clone(sc.latest)
	if sc.success != nil {
		out.LastSuccess = clone(sc.success)
	}
	m.mu.Unlock()
	if out.LastSuccess != nil {
		a.reresolveOpenAIBindingEffort(out.LastSuccess)
		if out.LatestAttempt.ID == out.LastSuccess.ID {
			out.LatestAttempt.Models = out.LastSuccess.Models
		}
	}
	if out.LatestAttempt.FinishedAt == nil {
		out.LatestAttempt.Cause = "refresh_interrupted"
		if out.Refreshing && activeFlight.ID == out.LatestAttempt.ID {
			out.LatestAttempt.Cause = "refresh_in_progress"
		}
	}
	out.Stale = !out.Current || out.LatestAttempt.Outcome != Success ||
		out.LatestAttempt.FinishedAt == nil || out.LastSuccess == nil || out.LastSuccess.ID != out.LatestAttempt.ID
	return out, nil
}
