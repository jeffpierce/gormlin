package bridge

import (
	"log/slog"
)

// routeHandler is one schema's routing step. Every route has this shape except
// RouteOnboardingAPIKey, which takes its dependencies explicitly and is adapted
// below rather than being reshaped.
type routeHandler func(env Envelope, deps Deps, log *slog.Logger)

// routeFor delegates schema lookup to the single owner for each domain.
func (r *Router) routeFor(schema string) routeHandler {
	if handler := r.routeForMS365(schema); handler != nil {
		return handler
	}
	if handler := r.routeForMCP(schema); handler != nil {
		return handler
	}
	if handler := r.routeForInteraction(schema); handler != nil {
		return handler
	}
	if handler := r.routeForWork(schema); handler != nil {
		return handler
	}
	if handler := r.routeForMessage(schema); handler != nil {
		return handler
	}
	if handler := r.routeForProviders(schema); handler != nil {
		return handler
	}
	if handler := r.routeForPalace(schema); handler != nil {
		return handler
	}
	if handler := r.routeForBrowser(schema); handler != nil {
		return handler
	}
	if handler := r.routeForDiagnostics(schema); handler != nil {
		return handler
	}
	if handler := r.routeForArtifacts(schema); handler != nil {
		return handler
	}
	if handler := r.routeForOnboarding(schema); handler != nil {
		return handler
	}
	return nil
}
