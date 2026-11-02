package main

func init() {
	surfaces = append(surfaces,
		Surface{
			Name: "config",
			Pkg:  seamPkg,
			Roots: []string{
				"ConfigView", "ConfigReadQuery", "ConfigApplyCommand", "ConfigApplyReceipt",
				"RequestTargetsView",
				"RequestPolicyQuery", "RequestPolicySummary", "TimePolicySummary",
				"FaceState",
			},
			Schemas: []string{"SchemaConfigRead", "SchemaConfigApply", "SchemaPolicySummary", "SchemaTimePolicySummary", "SchemaRequestTargetsRead"},
			Open:    []string{"OpaqueID"},
		},
	)
}
