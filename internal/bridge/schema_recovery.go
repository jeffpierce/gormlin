package bridge

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Preserve the existing wire spellings and seam-owned aliases.
const (
	SchemaRecoveryInspect  = seam.SchemaRecoveryInspect
	SchemaRecoveryContinue = seam.SchemaRecoveryContinue
	SchemaRecoveryPreview  = seam.SchemaRecoveryPreview
	SchemaRecoveryAdopt    = seam.SchemaRecoveryAdopt
	SchemaRecoveryStop     = seam.SchemaRecoveryStop
)

func registerRecoverySchemas(table map[Kind]map[string]struct{}) {
	table[KindCommand][SchemaRecoveryContinue] = struct{}{}
	table[KindCommand][SchemaRecoveryAdopt] = struct{}{}
	table[KindCommand][SchemaRecoveryStop] = struct{}{}
	table[KindQuery][SchemaRecoveryInspect] = struct{}{}
	table[KindQuery][SchemaRecoveryPreview] = struct{}{}
	table[KindReply][SchemaRecoveryInspect] = struct{}{}
	table[KindReply][SchemaRecoveryContinue] = struct{}{}
	table[KindReply][SchemaRecoveryPreview] = struct{}{}
	table[KindReply][SchemaRecoveryAdopt] = struct{}{}
	table[KindReply][SchemaRecoveryStop] = struct{}{}
}
