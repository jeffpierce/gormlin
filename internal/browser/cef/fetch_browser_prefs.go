//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
#include "shim_fetch_prefs.h"
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"runtime"
)

// Key identifies the browser for the host's own records.
func (s *FetchSession) Key() BrowserKey { return s.key }

func (s *FetchSession) setLanguage(ctx context.Context, language string) error {
	return s.windowlessCall(ctx, func() error {
		units := utf16Units(language)
		ok := C.shim_fetch_set_language(C.int(s.handle), u16ptr(units), C.int(len(units)))
		runtime.KeepAlive(units)
		if ok == 0 {
			// The page still loads. The tool reports the language it presented.
			s.host.log.Warn("cef.fetch.language_not_set", "module", moduleBrowser, "receipt", true, "handle", s.handle,
				"cause", "chromium_refused_the_preference", "effect", "page_sees_the_default_language")
		}
		return nil
	})
}

func (s *FetchSession) load(ctx context.Context, url string) error {
	return s.windowlessCall(ctx, func() error {
		units := utf16Units(url)
		ok := C.shim_load_url(C.int(s.handle), u16ptr(units), C.int(len(units)))
		runtime.KeepAlive(units)
		if ok == 0 {
			return fmt.Errorf("cef: fetch browser %d has no page to load the address in", s.handle)
		}
		return nil
	})
}

// UseProxy sends every connection of this browser's own profile, sockets and
// loopback included, to the SOCKS5 listener on a loopback port. With the
// listener gone nothing connects. It also stops Chromium opening connections
// ahead of need. Call it before the browser's first request.
func (s *FetchSession) UseProxy(ctx context.Context, port int) error {
	return s.windowlessCall(ctx, func() error {
		if C.shim_fetch_set_proxy(C.int(s.handle), C.int(port)) == 0 {
			return errors.New("cef: the browser's connections could not be sent through the site check")
		}
		return nil
	})
}
