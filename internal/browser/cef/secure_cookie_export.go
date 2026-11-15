//go:build windows || darwin || linux

package cef

/*
#include <stdint.h>
#include "shim.h"
extern int shim_secure_cookies_visit(uint64_t);
*/
import "C"

import (
	"context"
	"errors"
)

func (h *Host) ExportSecureCookiesFor(ctx context.Context, profile *ProfileLease) *CookieExportTicket {
	r := newCookieRequest(profile, 0, false)
	t := &CookieExportTicket{request: r}
	h.startCookieOperation(ctx, r, DispatchLifecycle, func() error {
		if C.shim_secure_cookies_visit(C.uint64_t(r.id)) == 0 {
			return errors.New("cef: secure cookie visit was refused")
		}
		return nil
	})
	return t
}
func (h *Host) ExportSecureCookies(ctx context.Context) ([]SecureCookie, bool, error) {
	return nil, false, errors.New("cef: secure cookie export requires an exact profile lease")
}
