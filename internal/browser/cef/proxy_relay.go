//go:build windows || darwin || linux

package cef

/*
#include <stdlib.h>
#include "shim.h"
#include "shim_context_kind.h"
#include "shim_proxy_relay.h"
*/
import "C"

import (
	"context"
	"errors"
	"unsafe"
)

// ErrProfileGone: the private profile closed with its last tab.
var ErrProfileGone = errors.New("cef: the profile is closed")

// ProxyMode is where a visible profile's connections go.
type ProxyMode int

const (
	ProxySystem     ProxyMode = C.SHIM_PROXY_SYSTEM
	ProxyDirect     ProxyMode = C.SHIM_PROXY_DIRECT
	ProxyRelay      ProxyMode = C.SHIM_PROXY_RELAY
	ProxyConfigured ProxyMode = C.SHIM_PROXY_CONFIGURED
)

func pageProfile(private bool) C.int {
	if private {
		return C.SHIM_CONTEXT_PRIVATE
	}
	return C.SHIM_CONTEXT_CONTENT
}

// ProfileProxy reads the ordinary or the private profile's proxy preference.
func (h *Host) ProfileProxy(ctx context.Context, private bool) (mode ProxyMode, err error) {
	err = h.DoContentContext(ctx, func() error {
		mode = ProxyMode(C.shim_proxy_mode(pageProfile(private)))
		if mode == C.SHIM_PROXY_UNREADABLE {
			return errors.New("cef: the profile's proxy setting could not be read")
		}
		return nil
	})
	return mode, err
}

// UseRelay sends every new connection of the profile, loopback included, to
// the SOCKS5 relay on a loopback port. Chromium's network process learns it
// later; ProbeRelay shows when.
func (h *Host) UseRelay(ctx context.Context, private bool, port int) error {
	return h.DoContentContext(ctx, func() error {
		if C.shim_proxy_relay(pageProfile(private), C.int(port)) == 0 {
			return errors.New("cef: Chromium refused to send the profile's connections through the address check")
		}
		return nil
	})
}

// RestoreProxy puts back the mode ProfileProxy read before UseRelay.
func (h *Host) RestoreProxy(ctx context.Context, private bool, mode ProxyMode) error {
	return h.DoContentContext(ctx, func() error {
		if C.shim_proxy_restore(pageProfile(private), C.int(mode)) == 0 {
			return errors.New("cef: Chromium refused the profile's earlier proxy setting")
		}
		return nil
	})
}

// ProbeRelay sends one request of the profile to the relay's own port. The
// relay sees which way it came.
func (h *Host) ProbeRelay(ctx context.Context, private bool, port int, nonce string) error {
	return h.DoContentContext(ctx, func() error {
		text := C.CString(nonce)
		defer C.free(unsafe.Pointer(text))
		switch C.shim_proxy_probe(pageProfile(private), C.int(port), text) {
		case -1:
			return ErrProfileGone
		case 0:
			return errors.New("cef: the profile could not send the request that tests the address check")
		}
		return nil
	})
}

// staleRelay reports a relay setting an earlier run left on disk.
func staleRelay() string {
	switch C.shim_proxy_stale_cleared() {
	case 1:
		return "cleared"
	case 2:
		return "not_cleared"
	}
	return "none"
}
