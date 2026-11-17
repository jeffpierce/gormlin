package bridge

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (r *Router) routeForProviders(schema string) routeHandler {
	switch schema {
	case SourceModelsReadSchema:
		return r.routeSourceModelsRead
	case SchemaProviderTopologyRead:
		return r.routeProviderTopology
	case SchemaProviderModelsRead, SchemaProviderModelsRefresh:
		return r.routeProviderModels
	case SchemaProviderModelsRemove:
		return r.routeProviderModelRemove
	case seam.ProviderProbeOutcomeSchema:
		return r.routeProviderProbeOutcome
	case SchemaProviderAccountUpdate:
		return r.routeProviderAccountUpdate
	case SchemaProviderAccountSignIn:
		return r.routeProviderAccountSignIn
	case seam.ProviderRouteEnrollmentSchema:
		return r.routeProviderRouteEnrollment
	case SchemaConfigRead, SchemaConfigApply, SchemaPolicySummary:
		return r.routeConfig
	case SchemaTimePolicySummary:
		return r.routeTimePolicySummary
	case SchemaMoneyPolicySummary:
		return r.routeMoneyPolicySummary
	case seam.SchemaRequestTargetsRead:
		return r.routeRequestTargets
	}
	return nil
}
