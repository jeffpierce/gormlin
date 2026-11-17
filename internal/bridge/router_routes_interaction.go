package bridge

import "github.com/jeffpierce/gormlin/internal/seam"

func (r *Router) routeForInteraction(schema string) routeHandler {
	switch schema {
	case SchemaAskUserPending, SchemaAskUserAnswer:
		return r.routeAskUser
	case SchemaContainerRuntime, SchemaContainerRuntimeRefresh:
		return r.routeContainerRuntime
	case SchemaDefaultBrowser, SchemaDefaultBrowserAction:
		return r.routeDefaultBrowser
	case seam.SchemaFileOpen:
		return r.routeFileOpen
	case SchemaPermissionGrants, SchemaPermissionRevoke:
		return r.routePermissions
	case seam.SchemaWebMCPState, seam.SchemaWebMCPConsentAnswer, seam.SchemaWebMCPInteractionAnswer, seam.SchemaWebMCPGrantForget:
		return r.routeWebMCP
	case SchemaPlanState, SchemaPlanDecide:
		return r.routePlan
	case SchemaLiveControlQuery, SchemaLiveControlCommand, SchemaLiveControlRead, SchemaLiveControlHistory:
		return r.routeLiveControl
	}
	return nil
}
