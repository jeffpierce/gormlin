package palacebackup

import "github.com/jeffpierce/gormlin/internal/palace"

// The real store answers the read-only set lookup the gate path needs.
var _ SetLookup = (*palace.Store)(nil)
