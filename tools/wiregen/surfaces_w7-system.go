package main

func init() {
	surfaces = append(surfaces,
		Surface{
			Name:    "security",
			Pkg:     seamPkg,
			Roots:   []string{"SecurityConfig", "PagePermissionRule", "MCPSandbox", "PermissionGrantsReply", "PermissionRevokeRequest", "ContainerRuntimeState"},
			Schemas: []string{"SchemaPermissionGrants", "SchemaPermissionRevoke", "SchemaContainerRuntime", "SchemaContainerRuntimeRefresh"},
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
	)
}
