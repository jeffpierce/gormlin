package bridge

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Preserve the existing wire spellings and seam-owned aliases.
const (
	SchemaHostDiagnostics    = seam.SchemaHostDiagnostics
	SchemaDiagnosticSnapshot = "gormlin.diagnostic.snapshot.v1" // retired; retained as a source compatibility name only
	SchemaUsageSummary       = seam.SchemaUsageSummary
	SchemaUIEvent            = seam.SchemaUIEvent
)

func registerDiagnosticSchemas(table map[Kind]map[string]struct{}) {
	table[KindQuery][SchemaUsageSummary] = struct{}{}
	table[KindQuery][seam.SchemaUsageHistory] = struct{}{}
	table[KindReply][seam.SchemaUsageHistory] = struct{}{}
	table[KindQuery][seam.SchemaBillingReport] = struct{}{}
	table[KindQuery][SchemaHostDiagnostics] = struct{}{}
	table[KindCommand][SchemaUIEvent] = struct{}{}
	table[KindReply][SchemaUsageSummary] = struct{}{}
	table[KindReply][seam.SchemaBillingReport] = struct{}{}
	table[KindReply][SchemaHostDiagnostics] = struct{}{}
	table[KindReply][SchemaUIEvent] = struct{}{}
}
