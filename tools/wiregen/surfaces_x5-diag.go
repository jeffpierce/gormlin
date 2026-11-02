package main

func init() {
	surfaces = append(surfaces,
		Surface{
			Name:    "hostDiagnostics",
			Pkg:     seamPkg,
			Roots:   []string{"HostDiagnosticsRequest", "HostDiagnosticsReply"},
			Schemas: []string{"SchemaHostDiagnostics"},
			Open:    []string{"OpaqueID"},
		},
	)
}
