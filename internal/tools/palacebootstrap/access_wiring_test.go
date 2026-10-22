package palacebootstrap

import "github.com/jeffpierce/gormlin/internal/palace"

// The real bootstrap service answers the resolve-only lookup the gate path needs.
var _ RouteResolver = (*palace.BootstrapService)(nil)
