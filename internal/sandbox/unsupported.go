//go:build !linux && !darwin && !windows

package sandbox

import "fmt"

// wrap refuses: no confinement mechanism ships on this platform, and a child
// is never run unconfined silently.
func (*Confiner) wrap(launchSpec, string, []string) (wrapped, error) {
	return wrapped{}, fmt.Errorf("%w: agent child processes cannot be confined on this platform", ErrNoMechanism)
}
