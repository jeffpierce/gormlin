//go:build darwin || linux

package wheel

import "runtime"

// CEF's Mac precise-pixel event and Linux Aura offset preserve pixel deltas.
func Resolve(dx, dy int32) (Resolution, error) {
	return direct(dx, dy, runtime.GOOS), nil
}
