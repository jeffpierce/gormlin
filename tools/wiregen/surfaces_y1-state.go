package main

func init() {
	surfaces = append(surfaces, Surface{
		Name:    "stateChanged",
		Pkg:     seamPkg,
		Roots:   []string{"StateChanged"},
		Schemas: []string{"SchemaStateChanged"},
	})
}
