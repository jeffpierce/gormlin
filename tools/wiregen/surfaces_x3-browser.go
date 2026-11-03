package main

func init() {
	surfaces = append(surfaces,
		Surface{
			Name:    "browser",
			Pkg:     seamPkg,
			Roots:   []string{"BrowserStateEvent", "BrowserControlEvent", "BrowserControlResult", "BrowserPageActivatedEvent"},
			Schemas: []string{"SchemaBrowserState", "SchemaBrowserControl", "SchemaBrowserPageActivated"},
			Open:    []string{"OpaqueID"},
		},
	)
}
