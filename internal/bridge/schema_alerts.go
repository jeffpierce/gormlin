package bridge

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Preserve the existing wire spellings and seam-owned aliases.
const (
	SchemaAlertsRead  = seam.SchemaAlertsRead
	SchemaAlertsApply = seam.SchemaAlertsApply
)
