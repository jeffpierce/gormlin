//go:build windows || darwin || linux

package cef

import "errors"

// SecureGenerationIdle observes the callback-owned census, including pending
// native popup/DevTools construction. Tab and event-queue projections are not
// consulted. The returned wake and result are one atomic observation.
func (h *Host) SecureGenerationIdle(g SecureGeneration) (bool, <-chan struct{}, error) {
	h.initLifecycle()
	h.life.mu.Lock()
	defer h.life.mu.Unlock()
	if !g.Valid() || g.epoch != h.life.epoch || h.life.profiles[g] == nil {
		return false, h.life.changed, errors.New("cef: secure generation is not owned by this host")
	}
	for _, profile := range h.life.nativeProfiles {
		if profile == g.token {
			return false, h.life.changed, nil
		}
	}
	return true, h.life.changed, nil
}
