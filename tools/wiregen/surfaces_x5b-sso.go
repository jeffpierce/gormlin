package main

const ssoPkg = "github.com/jeffpierce/gormlin/internal/sso"

func init() {
	surfaces = append(surfaces,
		Surface{
			Name:    "secureBrowsing",
			Pkg:     ssoPkg,
			Roots:   []string{"Request", "Reply"},
			Schemas: []string{"SchemaSecureBrowsing"},
			Open:    []string{"OpaqueID"},
		},
	)
}
