package bridge

import (
	"github.com/jeffpierce/gormlin/internal/computeruse"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (r *Router) routeForDiagnostics(schema string) routeHandler {
	switch schema {
	case SchemaHostDiagnostics:
		return r.routeHostDiagnostics
	case SchemaUIEvent:
		return r.routeUIEvent
	case computeruse.Schema:
		return r.routeComputerUse
	case SchemaUsageSummary:
		return r.routeUsageSummary
	case seam.SchemaUsageHistory:
		return r.routeUsageHistory
	case seam.SchemaConversationTurnRoutes:
		return r.routeTurnRoutes
	case seam.SchemaBillingReport:
		return r.routeBillingReport
	case seam.SchemaPricingStatus, seam.SchemaPricingRead, SchemaPricingRefresh, SchemaPricingRecalculate:
		return r.routePricing
	case seam.SchemaSubscriptionChargeRecord, seam.SchemaSubscriptionChargeHistory, seam.SchemaSubscriptionPeriodCompare:
		return r.routeSubscriptionComparison
	case seam.SchemaAlertsRead, seam.SchemaAlertsApply:
		return r.routeAlerts
	}
	return nil
}
