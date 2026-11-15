//go:build windows || darwin || linux

package cef

/*
#include "shim_context_kind.h"
*/
import "C"

// PagePermissionProfile is native ingress metadata, not a document identity or
// a Go ownership claim. The native request record owns its exact context ref.
type PagePermissionProfile struct {
	Browser    BrowserKey
	Generation SecureGeneration
	Secure     bool
	kind       int
}

func (p PagePermissionProfile) Valid() bool {
	return p.Browser.Valid() && p.ContextValid()
}

func (p PagePermissionProfile) ContextValid() bool {
	return (p.kind == int(C.SHIM_CONTEXT_CONTENT) || p.kind == int(C.SHIM_CONTEXT_SECURE)) && (!p.Secure || p.Generation.Valid())
}

func permissionProfile(epoch, browser, generation uint64, kind int, handle Handle) PagePermissionProfile {
	p := PagePermissionProfile{Browser: BrowserKey{epoch: epoch, token: browser, handle: handle}, Secure: kind == int(C.SHIM_CONTEXT_SECURE), kind: kind}
	if p.Secure {
		p.Generation = SecureGeneration{epoch: epoch, token: generation}
	}
	return p
}
