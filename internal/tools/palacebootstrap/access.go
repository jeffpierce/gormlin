// Gormlin-native; nothing ported.
//
// access.go builds the access request for a decoded palace_bootstrap call and
// asks the face gate before any role database is read
// Class table: bootstrap is
// a read on all six RESOLVED role databases.
//
// The request only carries a profile name and a partial scope, so the roles
// are resolved first (profile baseline + scope overlay, internal/palace/
// bootstrap_resolve.go) without reading any of them. The handler then runs
// the captured routing after authorization, so a profile edited between
// authorization and execution cannot widen what is read. With no gate on ctx (in-app dispatch) nothing is resolved here and the
// request runs exactly as the caller sent it.
package palacebootstrap

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RouteResolver is the resolve-only half of *palace.BootstrapService. It is
// kept as its own interface, asserted on the service, so
// seam.PalaceBootstrapService is not widened.
type RouteResolver interface {
	ResolveBootstrapScope(ctx context.Context, req seam.PalaceBootstrapRequest) (seam.PalaceBootstrapScope, error)
}

// bootstrapPreparer resolves once and binds execution to that immutable
// capture. The closure is host-created and cannot be supplied over the wire.
type bootstrapPreparer interface {
	PrepareBootstrap(context.Context, seam.PalaceBootstrapRequest, string, bool, string) (seam.PalaceBootstrapScope, func(context.Context) (seam.PalaceBootstrapResponse, error), error)
}

// roleDatabases lists the non-empty resolved role databases in role order,
// each once.
func roleDatabases(scope seam.PalaceBootstrapScope) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, 6)
	for _, name := range []string{scope.Personal, scope.Shared, scope.About, scope.Project, scope.Sessions, scope.Handoff} {
		if name == "" {
			continue
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	return out
}

// authorizeBootstrap resolves and authorizes one decoded call, and returns the
// request or prepared closure the service must execute. Native services are
// prepared even without a gate, keeping workspace profile and fallback coherent. A refusal from the resolver (no routing, unknown profile, invalid
// name) or from the gate is returned exactly as given.
func authorizeBootstrap(ctx context.Context, service seam.PalaceBootstrapService, p bootstrapRequest, personalFallback string) (seam.PalaceBootstrapRequest, func(context.Context) (seam.PalaceBootstrapResponse, error), error) {
	req := p.request()
	var execute func(context.Context) (seam.PalaceBootstrapResponse, error)
	if p.Action != actionBootstrap {
		return req, nil, invalid("unknown Palace bootstrap action")
	}
	access := seam.PalaceAccessRequest{Family: FamilyName, Action: p.Action, Class: seam.PalaceAccessClassRead}
	if preparer, ok := service.(bootstrapPreparer); ok {
		scope, prepared, err := preparer.PrepareBootstrap(ctx, req, personalFallback, true, "")
		if err != nil {
			return req, nil, serviceError(err)
		}
		execute = prepared
		access.Databases = roleDatabases(scope)
	} else if seam.PalaceGateFrom(ctx) != nil {
		resolver, ok := service.(RouteResolver)
		if !ok {
			return req, nil, unavailable("this Palace bootstrap service cannot resolve its role databases, so access to it cannot be checked")
		}
		scope, err := resolver.ResolveBootstrapScope(ctx, req)
		if err != nil {
			return req, nil, serviceError(err)
		}
		if scope.Personal == "" {
			scope.Personal = personalFallback
		}
		// Never send the profile to a second lookup after authorization.
		req.Profile = ""
		req.Scope = &scope
		access.Databases = roleDatabases(scope)
	}
	slog.DebugContext(ctx, "Palace access request", "module", "tools", "family", access.Family, "action", access.Action, "class", access.Class, "databases", access.Databases)
	if err := seam.AuthorizePalace(ctx, access); err != nil {
		slog.DebugContext(ctx, "Palace access refused", "module", "tools", "family", access.Family, "action", access.Action, "class", access.Class, "databases", access.Databases, "error", err)
		return req, nil, err
	}
	return req, execute, nil
}
