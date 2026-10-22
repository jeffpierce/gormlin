package usage

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

func policyScope(a seam.UsageAttribution) seam.RequestLimitScope {
	return seam.UsagePolicyScope(a)
}

func sameScope(a seam.UsageAttribution, scope seam.RequestLimitScope) bool {
	return seam.UsageMatchesPolicyScope(a, scope)
}
