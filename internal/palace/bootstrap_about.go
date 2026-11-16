package palace

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// fillSetupAbout routes an about role the workspace, the named profile and the
// explicit scope all left empty to the database the setup profile names
// (seam.PalaceSetupProfile), which a new profile's setup writes. It runs only on
// a route that already names a role, so a call naming nothing still refuses. A
// registry that cannot be read, or has no setup profile, leaves the role empty:
// this never turns a working call into a refusal. The registry revision the role
// came from is reported as the route's profile revision.
func (b *BootstrapService) fillSetupAbout(ctx context.Context, route ScopeProfile, registry ProfileRegistry, revision uint64) (ScopeProfile, uint64) {
	if route.About != "" {
		return route, revision
	}
	source, sourceRevision := registry, revision
	if source == nil {
		read, readRevision, err := b.profileRegistry(ctx)
		if err != nil || read == nil {
			return route, revision
		}
		source, sourceRevision = read, readRevision
	}
	setup, ok := source[seam.PalaceSetupProfile]
	if !ok || setup.About == "" {
		return route, revision
	}
	filled := route
	filled.About = setup.About
	if filled.validate() != nil {
		return route, revision
	}
	return filled, sourceRevision
}
