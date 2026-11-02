package main

func init() {
	surfaces = append(surfaces,
		Surface{
			Name:    "browser",
			Pkg:     seamPkg,
			Roots:   []string{"BrowserStateEvent", "BrowserControlEvent", "BrowserControlResult"},
			Schemas: []string{"SchemaBrowserState", "SchemaBrowserControl"},
			Open:    []string{"OpaqueID"},
		},
	)
}
