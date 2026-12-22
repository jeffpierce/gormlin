//go:build windows || darwin || linux

package cef

/*
#include <stdlib.h>
*/
import "C"

import (
	"errors"
	"io"
	"time"
	"unsafe"
)

// goCefExternalOpen answers one https://gormlin-objects request for the C
// resource handler: a status, headers and either an inline body (refusals,
// empty objects) or a stream handle the handler then drains with
// goCefExternalRead. rangeHdr is the request's Range header (may be empty).
//
//export goCefExternalOpen
func goCefExternalOpen(rawURL *C.ushort, rawLen C.int, rangeHdr *C.ushort, rangeLen C.int,
	handleOut *C.ulonglong, lengthOut *C.longlong, bodyOut **C.uchar, bodyLen *C.int,
	mimeOut **C.char, dispositionOut **C.char, rangeOut **C.char, statusOut *C.int) C.int {
	if rawURL == nil || rawLen < 0 || rawLen > 4096 || rangeLen < 0 || rangeLen > 512 ||
		handleOut == nil || lengthOut == nil || bodyOut == nil || bodyLen == nil ||
		mimeOut == nil || dispositionOut == nil || rangeOut == nil || statusOut == nil {
		return 0
	}
	started := time.Now()
	header := ""
	if rangeHdr != nil && rangeLen > 0 {
		header = decodeUTF16(rangeHdr, rangeLen)
	}
	url := decodeUTF16(rawURL, rawLen)
	res := externalObjectOpen(url, header)
	if h := getActiveHost(); h != nil {
		h.log.Info("cef.shell.external_resource", "module", moduleBrowser,
			"receipt", true, "kind", 2, "status", res.status, "bytes", res.length, "object_bytes", res.size,
			"range", header, "partial", res.partial, "streaming", res.handle != 0,
			"open_streams", streams.open(), "duration_ms", time.Since(started).Milliseconds())
	}
	return answerOpen(res, handleOut, lengthOut, bodyOut, bodyLen, mimeOut, dispositionOut, rangeOut, statusOut)
}

// goCefFileOpen is goCefExternalOpen for a gated page's local file. 0: no gate
// holds the page, and Chromium loads the file.
//
//export goCefFileOpen
func goCefFileOpen(browserID C.int, rawURL *C.ushort, rawLen C.int, rangeHdr *C.ushort, rangeLen C.int,
	handleOut *C.ulonglong, lengthOut *C.longlong, bodyOut **C.uchar, bodyLen *C.int,
	mimeOut **C.char, dispositionOut **C.char, rangeOut **C.char, statusOut *C.int) C.int {
	header := ""
	if rangeHdr != nil && rangeLen > 0 && rangeLen <= 512 {
		header = decodeUTF16(rangeHdr, rangeLen)
	}
	fileScopes.mu.Lock()
	page := fileScopes.pages[int(browserID)]
	fileScopes.mu.Unlock()
	res, held := serveGatedFile(int(browserID), page, decodeUTF16(rawURL, rawLen), header)
	if !held {
		return 0
	}
	return answerOpen(res, handleOut, lengthOut, bodyOut, bodyLen, mimeOut, dispositionOut, rangeOut, statusOut)
}

// answerOpen hands an answer to the C resource handler, which frees it.
func answerOpen(res externalOpen, handleOut *C.ulonglong, lengthOut *C.longlong, bodyOut **C.uchar, bodyLen *C.int,
	mimeOut **C.char, dispositionOut **C.char, rangeOut **C.char, statusOut *C.int) C.int {
	allocation := res.body
	if len(allocation) == 0 {
		allocation = []byte{0} // Stable allocation for a valid zero-byte body.
	}
	mem := C.CBytes(allocation)
	if mem == nil {
		streams.close(res.handle, "alloc_failed")
		return 0
	}
	mimeMem, dispMem, rangeMem := C.CString(res.mime), C.CString(res.disposition), C.CString(res.contentRange)
	if mimeMem == nil || dispMem == nil || rangeMem == nil {
		for _, p := range []unsafe.Pointer{mem, unsafe.Pointer(mimeMem), unsafe.Pointer(dispMem), unsafe.Pointer(rangeMem)} {
			if p != nil {
				C.free(p)
			}
		}
		streams.close(res.handle, "alloc_failed")
		return 0
	}
	*bodyOut, *bodyLen = (*C.uchar)(mem), C.int(len(res.body))
	*mimeOut, *dispositionOut, *rangeOut, *statusOut = mimeMem, dispMem, rangeMem, C.int(res.status)
	*handleOut, *lengthOut = C.ulonglong(res.handle), C.longlong(res.length)
	return 1
}

// goCefExternalRead copies up to n bytes of the stream's window into buf. It
// returns the byte count, or 0 at the end of the window or on a read error
// (the stream closes itself and logs the cause), blocking for one file read.
//
//export goCefExternalRead
func goCefExternalRead(handle C.ulonglong, buf unsafe.Pointer, n C.int) C.int {
	if buf == nil || n <= 0 {
		return 0
	}
	s := streams.get(uint64(handle))
	if s == nil {
		return 0
	}
	got, err := s.read(unsafe.Slice((*byte)(buf), int(n)))
	if err != nil {
		if errors.Is(err, io.EOF) {
			streams.close(uint64(handle), "complete")
		} else {
			streams.close(uint64(handle), "read_error")
		}
		return 0
	}
	return C.int(got)
}

// goCefExternalClose ends a stream. reason: 2 cancelled, anything else released.
//
//export goCefExternalClose
func goCefExternalClose(handle C.ulonglong, reason C.int) {
	if handle == 0 {
		return
	}
	name := "released"
	switch reason {
	case 2:
		name = "cancelled"
	}
	streams.close(uint64(handle), name)
}
