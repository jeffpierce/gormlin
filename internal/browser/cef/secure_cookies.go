//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
extern int shim_secure_cookies_visit(int request);
extern int shim_secure_cookie_set(int request, int index,
    const unsigned short* url, int url_len, const unsigned short* name, int name_len,
    const unsigned short* value, int value_len, const unsigned short* domain, int domain_len,
    const unsigned short* path, int path_len, int secure, int httponly,
    long long creation, int has_expires, long long expires, int same_site, int priority);
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// SecureCookieCap bounds one export or import of the secure profile's jar.
const SecureCookieCap = 10000

// SecureCookie is one cookie of the secure profile. Domain is as Chrome keeps
// it: a leading "." for a domain cookie, the bare host for a host cookie.
// Expires is zero for a session cookie.
type SecureCookie struct {
	Name, Value, Domain, Path string
	Secure, HTTPOnly          bool
	SameSite, Priority        int
	Creation, Expires         time.Time
}

// cef_basetime_t counts microseconds from 1601-01-01 UTC.
const windowsEpochOffsetMicros = 11644473600 * 1000000

func fromBaseTime(v int64) time.Time {
	if v == 0 {
		return time.Time{}
	}
	return time.UnixMicro(v - windowsEpochOffsetMicros).UTC()
}

func toBaseTime(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMicro() + windowsEpochOffsetMicros
}

type cookieRequest struct {
	cookies  []SecureCookie
	results  []int8 // import: 0 pending, 1 set, -1 failed
	pending  int
	capped   bool
	finished chan struct{}
}

var (
	cookieRequestsMu sync.Mutex
	cookieRequests   = map[int]*cookieRequest{}
	cookieRequestID  atomic.Int32
)

func newCookieRequest(n int) (int, *cookieRequest) {
	id := int(cookieRequestID.Add(1))
	req := &cookieRequest{results: make([]int8, n), pending: n, finished: make(chan struct{})}
	cookieRequestsMu.Lock()
	cookieRequests[id] = req
	cookieRequestsMu.Unlock()
	return id, req
}

func dropCookieRequest(id int) {
	cookieRequestsMu.Lock()
	delete(cookieRequests, id)
	cookieRequestsMu.Unlock()
}

// ExportSecureCookies reads the secure profile's cookies, at most
// SecureCookieCap; capped reports that more existed. Values never reach a log.
func (h *Host) ExportSecureCookies(ctx context.Context) (cookies []SecureCookie, capped bool, err error) {
	started := time.Now()
	id, req := newCookieRequest(0)
	defer dropCookieRequest(id)
	if err := h.DoContext(ctx, func() error {
		if C.shim_secure_cookies_visit(C.int(id)) == 0 {
			return errors.New("cef: secure profile cookies cannot be accessed")
		}
		return nil
	}); err != nil {
		h.log.Warn("browser.secure.cookies_export_failed", "module", moduleBrowser, "receipt", true, "cause", err)
		return nil, false, err
	}
	select {
	case <-req.finished:
	case <-ctx.Done():
		h.log.Warn("browser.secure.cookies_export_failed", "module", moduleBrowser, "receipt", true,
			"cause", "visit did not complete", "error", ctx.Err(), "wait_ms", time.Since(started).Milliseconds())
		return nil, false, fmt.Errorf("cef: secure cookie export: %w", ctx.Err())
	}
	cookieRequestsMu.Lock()
	cookies, capped = req.cookies, req.capped
	cookieRequestsMu.Unlock()
	h.log.Debug("browser.secure.cookies_exported", "module", moduleBrowser, "count", len(cookies),
		"capped", capped, "wait_ms", time.Since(started).Milliseconds())
	return cookies, capped, nil
}

// ImportSecureCookies sets cookies into the secure profile and waits for
// CEF's results; failed counts cookies CEF refused (malformed or rejected).
func (h *Host) ImportSecureCookies(ctx context.Context, cookies []SecureCookie) (set, failed int, err error) {
	if len(cookies) > SecureCookieCap {
		cookies = cookies[:SecureCookieCap]
	}
	if len(cookies) == 0 {
		return 0, 0, nil
	}
	id, req := newCookieRequest(len(cookies))
	defer dropCookieRequest(id)
	err = h.DoContext(ctx, func() error {
		for i, c := range cookies {
			if C.int(setSecureCookie(id, i, c)) == 0 {
				goCefSecureCookieSet(C.int(id), C.int(i), 0)
			}
		}
		return nil
	})
	if err != nil {
		return 0, len(cookies), err
	}
	select {
	case <-req.finished:
	case <-ctx.Done():
		err = fmt.Errorf("cef: secure cookie import: %w", ctx.Err())
	}
	cookieRequestsMu.Lock()
	for _, r := range req.results {
		if r == 1 {
			set++
		} else {
			failed++
		}
	}
	cookieRequestsMu.Unlock()
	return set, failed, err
}

func setSecureCookie(id, index int, c SecureCookie) C.int {
	host := strings.TrimPrefix(c.Domain, ".")
	domain := ""
	if strings.HasPrefix(c.Domain, ".") {
		domain = c.Domain // a host cookie keeps an empty domain, or Chrome widens it
	}
	scheme, path := "http://", c.Path
	if c.Secure {
		scheme = "https://"
	}
	if path == "" {
		path = "/"
	}
	url, name, value := utf16Units(scheme+host+path), utf16Units(c.Name), utf16Units(c.Value)
	dom, p := utf16Units(domain), utf16Units(c.Path)
	hasExpires := C.int(0)
	if !c.Expires.IsZero() {
		hasExpires = 1
	}
	rc := C.shim_secure_cookie_set(C.int(id), C.int(index), u16ptr(url), C.int(len(url)),
		u16ptr(name), C.int(len(name)), u16ptr(value), C.int(len(value)), u16ptr(dom), C.int(len(dom)),
		u16ptr(p), C.int(len(p)), boolInt(c.Secure), boolInt(c.HTTPOnly),
		C.longlong(toBaseTime(c.Creation)), hasExpires, C.longlong(toBaseTime(c.Expires)),
		C.int(c.SameSite), C.int(c.Priority))
	runtime.KeepAlive(url)
	runtime.KeepAlive(name)
	runtime.KeepAlive(value)
	runtime.KeepAlive(dom)
	runtime.KeepAlive(p)
	return rc
}

func boolInt(v bool) C.int {
	if v {
		return 1
	}
	return 0
}

//export goCefSecureCookie
func goCefSecureCookie(request C.int, name *C.ushort, nameLen C.int, value *C.ushort, valueLen C.int,
	domain *C.ushort, domainLen C.int, path *C.ushort, pathLen C.int, secure C.int, httpOnly C.int,
	creation C.longlong, hasExpires C.int, expires C.longlong, sameSite C.int, priority C.int) {
	c := SecureCookie{Name: decodeUTF16(name, nameLen), Value: decodeUTF16(value, valueLen),
		Domain: decodeUTF16(domain, domainLen), Path: decodeUTF16(path, pathLen),
		Secure: secure != 0, HTTPOnly: httpOnly != 0, SameSite: int(sameSite), Priority: int(priority),
		Creation: fromBaseTime(int64(creation))}
	if hasExpires != 0 {
		c.Expires = fromBaseTime(int64(expires))
	}
	cookieRequestsMu.Lock()
	if req := cookieRequests[int(request)]; req != nil {
		req.cookies = append(req.cookies, c)
	}
	cookieRequestsMu.Unlock()
}

//export goCefSecureCookiesVisited
func goCefSecureCookiesVisited(request C.int, count C.int, capped C.int) {
	cookieRequestsMu.Lock()
	defer cookieRequestsMu.Unlock()
	if req := cookieRequests[int(request)]; req != nil {
		req.capped = capped != 0
		close(req.finished)
	}
}

//export goCefSecureCookieSet
func goCefSecureCookieSet(request C.int, index C.int, success C.int) {
	cookieRequestsMu.Lock()
	defer cookieRequestsMu.Unlock()
	req := cookieRequests[int(request)]
	if req == nil || int(index) < 0 || int(index) >= len(req.results) || req.results[index] != 0 {
		return
	}
	req.results[index] = -1
	if success != 0 {
		req.results[index] = 1
	}
	if req.pending--; req.pending == 0 {
		close(req.finished)
	}
}
