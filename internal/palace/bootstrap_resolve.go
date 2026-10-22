package palace

// bootstrap_resolve.go — resolve-only half of Bootstrap, for the Palace face
// access gate (docs/contracts/palace-face-access.md section 4).
//
// A bootstrap request names a profile and/or a partial scope; the databases it
// reads are only known after the profile registry and the scope overlay have
// been combined. The palace_bootstrap family must authorize READ on all six
// resolved role databases BEFORE any of them is touched, so this method runs
// the SAME resolveRoute Bootstrap runs and stops there: it acquires no View,
// reads no arm, writes nothing, and returns exactly the routing Bootstrap would
// have read. The family then hands that pinned scope back to Bootstrap as an
// explicit scope, so a profile edited between the two calls cannot make the
// executed routing differ from the authorized one (explicit always wins).
//
// W-native; no quarry provenance.

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ResolveBootstrapScope returns the six resolved role databases for req, with
// the same refusals Bootstrap gives for naming neither profile nor scope, an
// unknown profile, a profile without role routing, or an invalid database name.
func (b *BootstrapService) ResolveBootstrapScope(ctx context.Context, req seam.PalaceBootstrapRequest) (seam.PalaceBootstrapScope, error) {
	if b == nil || b.source == nil {
		return seam.PalaceBootstrapScope{}, projectionUnavailable("The Palace bootstrap service is unavailable.", CauseProjectionUnavailable)
	}
	if err := memoryContext(ctx); err != nil {
		return seam.PalaceBootstrapScope{}, err
	}
	route, _, err := b.resolveRoute(ctx, req)
	if err != nil {
		return seam.PalaceBootstrapScope{}, err
	}
	return route.toWire(), nil
}
