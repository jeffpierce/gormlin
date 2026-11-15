//go:build windows || darwin || linux

package cef

import (
	"context"
	"errors"
)

func (h *Host) ImportSecureCookiesFor(ctx context.Context, profile *ProfileLease, cookies []SecureCookie) *CookieImportTicket {
	// Reject before allocating result vectors, retaining native state or mutating.
	if len(cookies) > SecureCookieCap {
		var generation SecureGeneration
		if profile != nil {
			generation = profile.Generation()
		}
		r := &cookieRequest{generation: generation, original: len(cookies), pending: len(cookies), importing: true,
			capped: true, settled: true, native: NativeRetired, err: errors.New("cef: secure cookie import exceeds cap"), changed: make(chan struct{})}
		return &CookieImportTicket{request: r}
	}
	r := newCookieRequest(profile, len(cookies), true)
	t := &CookieImportTicket{request: r}
	if len(cookies) == 0 {
		r.mu.Lock()
		valid := !r.settled
		if valid {
			r.settled, r.complete = true, true
		}
		r.mu.Unlock()
		if valid {
			r.nativeReleased()
		}
		return t
	}
	snapshot := append([]SecureCookie(nil), cookies...)
	h.startCookieOperation(ctx, r, DispatchContent, func() error {
		var err error
		for i, c := range snapshot {
			if setSecureCookie(r.id, i, c) == 0 {
				r.recordSet(i, false)
				err = errors.New("cef: secure cookie set was refused")
			}
		}
		return err
	})
	return t
}

// The legacy shape cannot select a mutable global profile safely. Callers use
// the explicit-profile API and retain its eventual result instead.
func (h *Host) ImportSecureCookies(ctx context.Context, cookies []SecureCookie) (int, int, error) {
	return 0, len(cookies), errors.New("cef: secure cookie import requires an exact profile lease")
}
