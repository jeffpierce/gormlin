package main

func init() {
	surfaces = append(surfaces,
		Surface{
			Name:    "security",
			Pkg:     seamPkg,
			Roots:   []string{"SecurityConfig", "PagePermissionRule", "MCPSandbox", "PermissionGrantsReply", "PermissionRevokeRequest", "ContainerRuntimeState", "DefaultBrowserState", "DefaultBrowserActionCommand"},
			Schemas: []string{"SchemaPermissionGrants", "SchemaPermissionRevoke", "SchemaContainerRuntime", "SchemaContainerRuntimeRefresh", "SchemaDefaultBrowser", "SchemaDefaultBrowserAction"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name:    "computerUse",
			Pkg:     seamPkg,
			Roots:   []string{"ComputerUseRequest", "ComputerUseStatusReply"},
			Schemas: []string{"SchemaComputerUse"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name:    "mcpClient",
			Pkg:     seamPkg,
			Roots:   []string{"MCPStatusReply", "MCPControlRequest", "MCPServerState", "MCPCatalogRequest", "MCPCatalogPage"},
			Schemas: []string{"SchemaMCPStatus", "SchemaMCPControl", "SchemaMCPCatalog"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name:    "ms365Mcp",
			Pkg:     seamPkg,
			Roots:   []string{"MS365ActionRequest", "MS365Status"},
			Schemas: []string{"SchemaMS365Status", "SchemaMS365Action"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name:    "orphanRecovery",
			Pkg:     seamPkg,
			Roots:   []string{"OrphanInspectRequest", "OrphanReleaseCommand", "OrphanInspection", "OrphanReleaseReply"},
			Schemas: []string{"SchemaOrphanInspect", "SchemaOrphanRelease", "SchemaNativeOrphanAbandon"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name:    "uiEvent",
			Pkg:     seamPkg,
			Roots:   []string{"UIEvent", "UIEventAck"},
			Schemas: []string{"SchemaUIEvent"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name:    "askUser",
			Pkg:     "github.com/jeffpierce/gormlin/internal/askuser",
			Roots:   []string{"PendingReply", "Answer", "Reply"},
			Schemas: []string{"SchemaAskUserPending", "SchemaAskUserAnswer"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name:    "agentLifecycle",
			Pkg:     seamPkg,
			Roots:   []string{"AgentLifecycleRequest", "StandingAgentRetirement", "RetiredAgentsReply"},
			Schemas: []string{"SchemaAgentRetire", "SchemaAgentRestore", "SchemaAgentRetired"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name:    "workerRoster",
			Pkg:     seamPkg,
			Roots:   []string{"WorkerRosterRequest", "WorkerRosterPage", "WorkerRosterStopOutcome"},
			Schemas: []string{"WorkerRosterSchema"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name:    "discord",
			Pkg:     seamPkg,
			Roots:   []string{"DiscordAdminSettings", "DiscordAdminApply", "DiscordAdminReceipt", "DiscordDeliveryHistoryQuery", "DiscordDeliveryHistoryPage", "DiscordDeliveryReroute", "DiscordDelivery"},
			Schemas: []string{"SchemaDiscordAdminRead", "SchemaDiscordAdminApply", "SchemaDiscordDeliveryHistory", "SchemaDiscordDeliveryReroute"},
			Open:    []string{"OpaqueID"},
		},
	)
}
