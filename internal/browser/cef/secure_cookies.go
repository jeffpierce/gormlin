//go:build windows || darwin || linux

package cef

/*
#include <stdint.h>
#include "shim.h"
extern int shim_secure_cookie_set(uint64_t request, int index,
    const unsigned short* url, int url_len, const unsigned short* name, int name_len,
    const unsigned short* value, int value_len, const unsigned short* domain, int domain_len,
    const unsigned short* path, int path_len, int secure, int httponly,
    long long creation, int has_expires, long long expires, int same_site, int priority);
*/
import "C"

import (
	"runtime"
	"strings"
	"time"
)

const SecureCookieCap = 10000

type SecureCookie struct {
	Name, Value, Domain, Path string
	Secure, HTTPOnly          bool
	SameSite, Priority        int
	Creation, Expires         time.Time
}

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

func setSecureCookie(id uint64, index int, c SecureCookie) C.int {
	host, domain := strings.TrimPrefix(c.Domain, "."), ""
	if strings.HasPrefix(c.Domain, ".") {
		domain = c.Domain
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
	rc := C.shim_secure_cookie_set(C.uint64_t(id), C.int(index), u16ptr(url), C.int(len(url)),
		u16ptr(name), C.int(len(name)), u16ptr(value), C.int(len(value)), u16ptr(dom), C.int(len(dom)),
		u16ptr(p), C.int(len(p)), boolInt(c.Secure), boolInt(c.HTTPOnly), C.longlong(toBaseTime(c.Creation)),
		hasExpires, C.longlong(toBaseTime(c.Expires)), C.int(c.SameSite), C.int(c.Priority))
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
func goCefSecureCookie(request C.ulonglong, count C.int, total C.int, name *C.ushort, nameLen C.int, value *C.ushort, valueLen C.int,
	domain *C.ushort, domainLen C.int, path *C.ushort, pathLen C.int, secure C.int, httpOnly C.int,
	creation C.longlong, hasExpires C.int, expires C.longlong, sameSite C.int, priority C.int) {
	req := findCookieRequest(uint64(request))
	if req == nil {
		return
	}
	c := SecureCookie{Name: decodeUTF16(name, nameLen), Value: decodeUTF16(value, valueLen), Domain: decodeUTF16(domain, domainLen),
		Path: decodeUTF16(path, pathLen), Secure: secure != 0, HTTPOnly: httpOnly != 0, SameSite: int(sameSite), Priority: int(priority), Creation: fromBaseTime(int64(creation))}
	if hasExpires != 0 {
		c.Expires = fromBaseTime(int64(expires))
	}
	req.recordCookie(int(count), int(total), c)
}

//export goCefSecureCookiesVisited
func goCefSecureCookiesVisited(request C.ulonglong, count C.int, total C.int, capped C.int, incomplete C.int) {
	if req := findCookieRequest(uint64(request)); req != nil {
		req.visitFinished(int(count), int(total), capped != 0, incomplete != 0)
	}
}

//export goCefSecureCookieSet
func goCefSecureCookieSet(request C.ulonglong, index C.int, success C.int) {
	if req := findCookieRequest(uint64(request)); req != nil {
		req.recordSet(int(index), success != 0)
	}
}

//export goCefSecureCookieReady
func goCefSecureCookieReady(request C.ulonglong, success C.int) {
	if req := findCookieRequest(uint64(request)); req != nil {
		req.managerReady(success != 0)
	}
}

//export goCefSecureCookieReleased
func goCefSecureCookieReleased(request C.ulonglong) {
	if req := findCookieRequest(uint64(request)); req != nil {
		req.nativeReleased()
	}
}
