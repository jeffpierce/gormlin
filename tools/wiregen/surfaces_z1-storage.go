package main

func init() {
	surfaces = append(surfaces,
		Surface{
			Name:    "storage",
			Pkg:     seamPkg,
			Roots:   []string{"StorageRequest", "StorageReply"},
			Schemas: []string{"SchemaStorage"},
			Open:    []string{"OpaqueID"},
		},
	)
}
