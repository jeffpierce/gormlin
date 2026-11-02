package main

// Surface names one migrated wire surface: the Go package that owns its types,
// the root types the page sends or receives, and the schema-name constants that
// belong in the generated file. Everything reachable from Roots is emitted.
//
// To migrate the next surface, append an entry here and run
// `go run ./tools/wiregen` (see the recipe in the g1-wiregen report).
type Surface struct {
	Name    string
	Pkg     string
	Roots   []string
	Schemas []string
	// Open names string types whose constants are examples, not a closed set;
	// they map to plain string instead of a literal union.
	Open []string
}

const seamPkg = "github.com/jeffpierce/gormlin/internal/seam"

var surfaces = []Surface{
	{
		Name:    "alerts",
		Pkg:     seamPkg,
		Roots:   []string{"AlertsView", "AlertPreferenceCommand", "AlertApplyReceipt"},
		Schemas: []string{"SchemaAlertsRead", "SchemaAlertsApply"},
		Open:    []string{"OpaqueID"},
	},
}
