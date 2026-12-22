//go:build windows

package sandbox

import (
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// wrap leaves the command as it is and declares the child's token; Windows has
// no wrapper tool. It first puts the lasting folder protections in place the
// token relies on, the way the winspike harness proved them:
//   - full tier: a deny ACE for the sandbox SID on each protected root;
//   - otherwise: a Medium No-Read-Up label on each protected root and a Low
//     write label on the workspace, the tool cache and the fresh temp folder.
//
// A Project command gets its own environment instead (wrapProject).
func (c *Confiner) wrap(l launchSpec, exe string, args []string) (wrapped, error) {
	if l.project != nil {
		return c.wrapProject(l, exe, args)
	}
	w := wrapped{exe: exe, args: args}
	record := func(a ace, path string, changed bool, started time.Time) {
		if changed {
			w.changes = append(w.changes, fmt.Sprintf("%s on %s (%d ms)", a.sddl(), path, time.Since(started).Milliseconds()))
		}
	}
	apply := func(a ace, paths ...string) error {
		for _, p := range paths {
			started := time.Now()
			changed, err := a.ensure(p)
			if err != nil {
				return err
			}
			record(a, p, changed, started)
		}
		return nil
	}
	if l.full {
		if err := apply(denySandbox, l.masked...); err != nil {
			return wrapped{}, err
		}
		w.mechanism, w.confinement = "windows_restricted_token", seam.ConfineRestrictedToken
		return w, nil
	}
	if err := apply(noReadUp, l.masked...); err != nil {
		return wrapped{}, err
	}
	if err := apply(lowWrite, l.workspace, l.cache); err != nil {
		return wrapped{}, err
	}
	// The temp folder is new for every launch and removed after it, so its
	// label is not a lasting change worth a receipt line.
	if err := lowWrite.set(l.temp); err != nil {
		return wrapped{}, fmt.Errorf("set %s on %q: %w", lowWrite.sddl(), l.temp, err)
	}
	w.mechanism, w.confinement = "windows_low_integrity", seam.ConfineLowIntegrity
	return w, nil
}
