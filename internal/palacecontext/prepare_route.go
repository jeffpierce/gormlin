package palacecontext

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/palacescope"
	"github.com/jeffpierce/gormlin/internal/seam"
)

var errProfileCaptureUnavailable = errors.New("bootstrap profile capture unavailable")

type bootstrapPreparer interface {
	PrepareBootstrap(context.Context, seam.PalaceBootstrapRequest, string, string) (seam.PalaceBootstrapScope, func(context.Context) (seam.PalaceBootstrapResponse, error), error)
}

// prepareRoute pins one profile and revision for both bootstrap and whiff.
// A non-native service without capture can safely serve an explicit scope, but
// cannot establish coherent profile routing across two separate reads.
func (s *Service) prepareRoute(ctx context.Context, req seam.PalaceTurnContextRequest) (palacescope.WorkspaceBootstrapRoute, func(context.Context) (seam.PalaceBootstrapResponse, error), error) {
	route, err := palacescope.ResolveWorkspaceBootstrapUnresolved(req.WorkspaceRoot, seam.PalaceBootstrapRequest{}, req.Database)
	if err != nil || !palacescope.BootstrapRequestHasRoute(route.Request) {
		return route, nil, err
	}
	excluded := ""
	if req.PersonalDatabaseFailure != "" {
		excluded = req.Database
	}
	if preparer, ok := s.bootstrap.(bootstrapPreparer); ok {
		scope, prepared, err := preparer.PrepareBootstrap(ctx, route.Request, req.Database, excluded)
		if err != nil {
			route.Status, route.PersonalDatabase, route.ResolvedScope = "workspace_route_invalid", "", seam.PalaceBootstrapScope{}
			return route, nil, err
		}
		route.ResolvedScope, route.PersonalDatabase, route.ScopeResolved = scope, scope.Personal, true
		return route, prepared, nil
	}
	if route.Request.Profile != "" {
		route.Status, route.PersonalDatabase, route.ResolvedScope = "workspace_route_invalid", "", seam.PalaceBootstrapScope{}
		return route, nil, errProfileCaptureUnavailable
	}
	if excluded != "" && route.ResolvedScope.Personal == excluded {
		route.ResolvedScope.Personal, route.PersonalDatabase = "", ""
		route.Request.Scope = &route.ResolvedScope
	}
	return route, nil, nil
}
