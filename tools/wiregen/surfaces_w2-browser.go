package main


func init() {
	surfaces = append(surfaces,
		Surface{
			Name:    "clipboard",
			Pkg:     seamPkg,
			Roots:   []string{"ClipboardResultCommand", "ClipboardResultReply", "ClipboardRequestEvent", "ClipboardOutcomeEvent"},
			Schemas: []string{"SchemaClipboardRequest", "SchemaClipboardResult", "SchemaClipboardOutcome"},
		},
		Surface{
			Name:    "nativeZoom",
			Pkg:     seamPkg,
			Roots:   []string{"ShellZoomRequest", "ShellZoomReply"},
			Schemas: []string{"SchemaShellZoom"},
		},
		Surface{
			Name:    "permissionGrants",
			Pkg:     seamPkg,
			Roots:   []string{"PermissionRevokeCommand", "PermissionGrantsReply"},
			Schemas: []string{"SchemaPermissionGrants", "SchemaPermissionRevoke"},
		},
		Surface{
			Name:    "imageImport",
			Pkg:     seamPkg,
			Roots:   []string{"ImageImportRequest", "ImageImportReply"},
			Schemas: []string{"SchemaImageImport"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name:    "browserExtensions",
			Pkg:     seamPkg,
			Roots:   []string{"BrowserExtensionsCommand", "BrowserExtensionsListReply", "BrowserExtensionsDoneReply", "BrowserExtensionsEvent"},
			Schemas: []string{"SchemaBrowserExtensions"},
		},
	)
}
