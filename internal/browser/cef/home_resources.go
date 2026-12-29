//go:build windows || darwin || linux

package cef

/*
#include <stdlib.h>
*/
import "C"

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/browser/home"
)

const maxHomeResourceBytes = 32 << 20

// goCefHomeLookup is called from a CEF resource callback. It returns only C
// owned allocations; CEF may retain those bytes after this Go call returns.
// The provider copies its embedded bytes before returning, so no Go memory is
// retained by native code.
//
//export goCefHomeLookup
func goCefHomeLookup(rawURL *C.ushort, rawLen, privateProfile C.int, bodyOut **C.uchar,
	bodyLen *C.int, mimeOut **C.char, statusOut *C.int) C.int {
	if rawURL == nil || rawLen < 0 || bodyOut == nil || bodyLen == nil ||
		mimeOut == nil || statusOut == nil {
		return 0
	}
	if rawLen > 4096 {
		return 0
	}
	lookup := home.Lookup
	if privateProfile != 0 {
		lookup = home.LookupPrivate
	}
	body, mime, status := lookup(decodeUTF16(rawURL, rawLen))
	accepted := len(body) > 0 && len(body) <= maxHomeResourceBytes && mime != "" &&
		status >= 100 && status <= 599
	if h := getActiveHost(); h != nil {
		h.log.Info("cef.home.lookup", "module", moduleBrowser, "receipt", true,
			"status", status, "bytes", len(body), "mime", mime, "accepted", accepted, "private", privateProfile != 0)
	} else {
		slog.Info("cef.home.lookup", "module", moduleBrowser, "status", status,
			"bytes", len(body), "mime", mime, "accepted", accepted, "private", privateProfile != 0)
	}
	if !accepted {
		return 0
	}
	bodyMem := C.CBytes(body)
	if bodyMem == nil {
		return 0
	}
	mimeMem := C.CString(mime)
	if mimeMem == nil {
		C.free(bodyMem)
		return 0
	}
	*bodyOut = (*C.uchar)(bodyMem)
	*bodyLen = C.int(len(body))
	*mimeOut = mimeMem
	*statusOut = C.int(status)
	return 1
}
