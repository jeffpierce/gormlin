package main

func init() {
	surfaces = append(surfaces,
		Surface{
			Name: "usage",
			Pkg:  seamPkg,
			Roots: []string{"UsageSummaryRequest", "UsageSummaryReply", "UsageHistoryRequest", "UsageHistoryReply",
				"BillingReportQuery", "BillingReportPage",
				"SubscriptionChargeRecordRequest", "SubscriptionChargeEvidence", "SubscriptionChargeHistoryRequest",
				"SubscriptionChargeHistoryReply", "SubscriptionPeriodCompareRequest", "SubscriptionPeriodComparisonReply"},
			Schemas: []string{"SchemaUsageSummary", "SchemaUsageHistory", "SchemaBillingReport",
				"SchemaSubscriptionChargeRecord", "SchemaSubscriptionChargeHistory", "SchemaSubscriptionPeriodCompare"},
			Open: []string{"OpaqueID"},
		},
		Surface{
			Name: "pricing",
			Pkg:  seamPkg,
			Roots: []string{"PricingStatusReply", "PricingReadRequest", "PricingSnapshotMetadataPage", "PricingSnapshot",
				"PricingEstimate", "PricingRefreshRequest", "PricingRefreshReply", "PricingRecalculateRequest"},
			Schemas: []string{"SchemaPricingStatus", "SchemaPricingRead", "SchemaPricingRefresh", "SchemaPricingRecalculate"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name:    "moneyPolicy",
			Pkg:     seamPkg,
			Roots:   []string{"MoneyPolicyQuery", "MoneyPolicySummary"},
			Schemas: []string{"SchemaMoneyPolicySummary"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name:    "policyPark",
			Pkg:     seamPkg,
			Roots:   []string{"PolicyParksReadRequest", "PolicyParksReadReply", "PolicyParkRuleRequest", "PolicyParkRuleReply"},
			Schemas: []string{"SchemaPolicyParksRead", "SchemaPolicyParkRule"},
			Open:    []string{"OpaqueID"},
		},
	)
}
