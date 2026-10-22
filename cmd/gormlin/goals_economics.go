package main

import (
	"github.com/jeffpierce/gormlin/internal/goalefficiency"
	"github.com/jeffpierce/gormlin/internal/goalruntime"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/subscriptioncomparison"
	"github.com/jeffpierce/gormlin/internal/usage"
	"github.com/jeffpierce/gormlin/internal/usagevaluation"
)

type goalEconomics struct {
	subscription *subscriptioncomparison.Store
	efficiency   *goalefficiency.Service
}

func composeGoalEconomics(l *ledger.Ledger, usageStore *usage.Store, prices *pricingHost,
	runtime *goalruntime.Runtime, authority *goals.Store) goalEconomics {
	valuer := usagevaluation.New(usageStore, prices, usagevaluation.DefaultComparisonTier)
	return goalEconomics{
		subscription: subscriptioncomparison.NewStore(l, usageStore, valuer),
		efficiency:   goalefficiency.New(l, runtime, authority, authority),
	}
}
