//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
extern int shim_secure_context_renew(void);
extern unsigned int shim_context_readiness_state(void);
*/
import "C"

import (
	"context"
	"fmt"
	"time"
)

// The secure context's readiness bits (context_readiness.c).
const (
	secureContextReadyBit  = 0x04
	secureContextFailedBit = 0x20
)

// RenewSecureProfile ends a secure session's profile: the in-memory request
// context is replaced by a new one with its own off-the-record profile
// (shim_secure_context_renew), so the next secure tab sees nothing the last
// session held. The caller guarantees no secure tab is open. It waits, bounded
// by requestContextWaitLimit, for the new context to initialize.
func (h *Host) RenewSecureProfile(ctx context.Context) error {
	started := time.Now()
	var created C.int
	if err := h.DoContext(ctx, func() error {
		created = C.shim_secure_context_renew()
		return nil
	}); err != nil {
		return fmt.Errorf("cef: secure profile renewal: %w", err)
	}
	if created == 0 {
		return fmt.Errorf("cef: secure profile renewal failed: no new secure context, or it could not serve gormlin://home")
	}
	wait, cancel := context.WithTimeout(ctx, requestContextWaitLimit)
	defer cancel()
	ticker := time.NewTicker(requestContextPollPeriod)
	defer ticker.Stop()
	for {
		var state uint32
		if err := h.DoContext(wait, func() error {
			state = uint32(C.shim_context_readiness_state())
			return nil
		}); err != nil {
			return fmt.Errorf("cef: waiting for the renewed secure profile: ready_mask=0x%02x: %w", state, err)
		}
		switch {
		case state&secureContextFailedBit != 0:
			return fmt.Errorf("cef: renewed secure profile reported a nil context: ready_mask=0x%02x", state)
		case state&secureContextReadyBit != 0:
			h.log.Info("cef.secure_profile.renewed", "module", moduleBrowser, "receipt", true,
				"wait_ms", time.Since(started).Milliseconds())
			return nil
		}
		select {
		case <-wait.Done():
			return fmt.Errorf("cef: renewed secure profile not initialized after %s: ready_mask=0x%02x: %w",
				requestContextWaitLimit, state, wait.Err())
		case <-h.doneCh:
			return ErrHostClosed
		case <-ticker.C:
		}
	}
}
