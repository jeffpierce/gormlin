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
			Name:    "nativeFilePick",
			Pkg:     seamPkg,
			Roots:   []string{"NativeFilePickCommand", "NativeFilePickReply"},
			Schemas: []string{"SchemaNativeFilePick"},
		},
		Surface{
			Name:    "webmcp",
			Pkg:     seamPkg,
			Roots:   []string{"WebMCPState", "WebMCPConsentAnswer", "WebMCPConsentReply", "WebMCPInteractionAnswer", "WebMCPInteractionReply", "WebMCPGrantForget", "WebMCPGrantForgetReply"},
			Schemas: []string{"SchemaWebMCPState", "SchemaWebMCPConsentAnswer", "SchemaWebMCPInteractionAnswer", "SchemaWebMCPGrantForget"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name:  "browserAnswerPrime",
			Pkg:   seamPkg,
			Roots: []string{"BrowserAnswerPrimeState", "BrowserAnswerForward"},
			Open:  []string{"OpaqueID"},
		},
		Surface{
			Name:    "browserExtensions",
			Pkg:     seamPkg,
			Roots:   []string{"BrowserExtensionsCommand", "BrowserExtensionsListReply", "BrowserExtensionsDoneReply", "BrowserExtensionsEvent"},
			Schemas: []string{"SchemaBrowserExtensions"},
		},
	)
}
