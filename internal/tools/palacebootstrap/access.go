// W-native; no quarry provenance.
//
// access.go builds the access request for a decoded palace_bootstrap call and
// asks the face gate before any role database is read
// (docs/contracts/palace-face-access.md section 4). Class table: bootstrap is
// a read on all six RESOLVED role databases.
//
// The request only carries a profile name and a partial scope, so the roles
// are resolved first (profile baseline + scope overlay, internal/palace/
// bootstrap_resolve.go) without reading any of them. The handler then runs
// Bootstrap with the resolved routing pinned as an explicit scope, so a
// profile edited between authorization and execution cannot widen what is
// read. With no gate on ctx (in-app dispatch) nothing is resolved here and the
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
// request the service must execute. With no gate it returns the request
// unchanged. A refusal from the resolver (no routing, unknown profile, invalid
// name) or from the gate is returned exactly as given.
func authorizeBootstrap(ctx context.Context, service seam.PalaceBootstrapService, p bootstrapRequest) (seam.PalaceBootstrapRequest, error) {
	req := p.request()
	if p.Action != actionBootstrap {
		return req, invalid("unknown Palace bootstrap action")
	}
	access := seam.PalaceAccessRequest{Family: FamilyName, Action: p.Action, Class: seam.PalaceAccessClassRead}
	if seam.PalaceGateFrom(ctx) != nil {
		resolver, ok := service.(RouteResolver)
		if !ok {
			return req, unavailable("this Palace bootstrap service cannot resolve its role databases, so access to it cannot be checked")
		}
		scope, err := resolver.ResolveBootstrapScope(ctx, req)
		if err != nil {
			slog.DebugContext(ctx, "Palace bootstrap routing refused before access check", "module", "tools", "family", FamilyName, "error", err)
			return req, serviceError(err)
		}
		access.Databases = roleDatabases(scope)
		req.Scope = &scope
	}
	slog.DebugContext(ctx, "Palace access request", "module", "tools", "family", access.Family, "action", access.Action, "class", access.Class, "databases", access.Databases)
	if err := seam.AuthorizePalace(ctx, access); err != nil {
		slog.DebugContext(ctx, "Palace access refused", "module", "tools", "family", access.Family, "action", access.Action, "class", access.Class, "databases", access.Databases, "error", err)
		return req, err
	}
	return req, nil
}
