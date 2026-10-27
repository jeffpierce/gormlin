package modeldiscovery

import "context"

// RouteEvidence is the latest listing evidence for the current route identity
// and credential generation. Its observations retain the route generations
// where they were recorded.
type RouteEvidence struct {
	Current       bool
	Refreshing    bool
	LatestAttempt *RouteObservation
	LastSuccess   *RouteObservation
}

// ReadLatestRouteEvidence reads retained evidence across route generations.
// The supplied route generation must still be active, and its credential
// generation must match exactly before older evidence can be reused.
func (a *Authority) ReadLatestRouteEvidence(ctx context.Context, revision uint64, route RouteCoordinate,
	credentialGeneration int64) (RouteEvidence, error) {
	var out RouteEvidence
	if ctx == nil {
		ctx = context.Background()
	}
	if a == nil || a.db == nil || a.runtime == nil {
		return out, &Error{Cause: "authority_unavailable"}
	}
	if revision == 0 || !validRoute(route) || credentialGeneration < 1 {
		return out, &Error{Cause: "invalid_route"}
	}
	current, err := a.readRoute(ctx, revision, route)
	if err != nil {
		return out, err
	}
	if !current.Current || current.runtimeCredentialGeneration != credentialGeneration {
		return out, nil
	}
	out.Current = true
	m := &a.mem
	m.mu.Lock()
	for _, sc := range m.routeMatches(route, revision, true, false) {
		if sc.latest != nil && sc.latest.CredentialGeneration == credentialGeneration {
			out.LatestAttempt = clone(sc.latest)
			break
		}
	}
	for _, sc := range m.routeMatches(route, revision, true, true) {
		if sc.success.CredentialGeneration == credentialGeneration {
			out.LastSuccess = clone(sc.success)
			break
		}
	}
	m.mu.Unlock()
	if out.LastSuccess != nil {
		a.reresolveOpenAIEffort(out.LastSuccess)
	}
	a.mu.Lock()
	active, busy := a.flights[route.RouteInstanceID]
	out.Refreshing = busy && out.LatestAttempt != nil && active.ID == out.LatestAttempt.ID
	a.mu.Unlock()
	return out, nil
}
