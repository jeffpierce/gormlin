//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
int shim_favicon_image_start(int handle, unsigned long long id, const unsigned short* url, int url_len);
*/
import "C"

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"unsafe"
)

const MaxFaviconImageBytes = 256 * 1024

type faviconImageResult struct {
	PNG    []byte
	Status int
}

var faviconImages = struct {
	sync.Mutex
	next   uint64
	active map[uint64]chan faviconImageResult
}{active: make(map[uint64]chan faviconImageResult)}

// ReadFaviconImage uses the exact browser's renderer/network context. CEF's
// download_image has no cancellation handle. Eight native callbacks at most
// remain owned until CEF releases them, including after the caller cancels.
// Size limits apply to returned decoded PNG, not bytes transferred by Chromium.
func (h *Host) ReadFaviconImage(ctx context.Context, key BrowserKey, address string, allowed func() error) ([]byte, int, error) {
	units := utf16Units(address)
	var result chan faviconImageResult
	ticket := h.Dispatch(ctx, DispatchContent, allowed, func() error {
		current, ok := h.BrowserKey(key.Handle())
		if !ok || current != key {
			return ErrCloseTargetGone
		}
		if err := h.refuseNativeCloseContent(key.Handle()); err != nil {
			return err
		}
		faviconImages.Lock()
		if len(faviconImages.active) >= 8 {
			faviconImages.Unlock()
			return ErrHostBusy
		}
		faviconImages.next++
		id := faviconImages.next
		result = make(chan faviconImageResult, 1)
		faviconImages.active[id] = result
		faviconImages.Unlock()
		rc := C.shim_favicon_image_start(C.int(key.Handle()), C.ulonglong(id), u16ptr(units), C.int(len(units)))
		runtime.KeepAlive(units)
		if rc != 0 {
			goCefFaviconReleased(C.ulonglong(id))
			return errors.New("cef: favicon image read unavailable")
		}
		return nil
	})
	// Join the actual dispatch body, not an interrupted observation of it.
	if _, err := ticket.Wait(context.Background()); err != nil {
		return nil, 0, err
	}
	select {
	case <-ctx.Done():
		return nil, 0, ctx.Err()
	case value := <-result:
		return value.PNG, value.Status, nil
	}
}

//export goCefFaviconImage
func goCefFaviconImage(id C.ulonglong, status C.int, data *C.uchar, length C.int) {
	value := faviconImageResult{Status: int(status)}
	if data != nil && length > 0 && length <= MaxFaviconImageBytes {
		value.PNG = C.GoBytes(unsafe.Pointer(data), length)
	}
	faviconImages.Lock()
	if channel := faviconImages.active[uint64(id)]; channel != nil {
		select {
		case channel <- value:
		default:
		}
	}
	faviconImages.Unlock()
}

//export goCefFaviconReleased
func goCefFaviconReleased(id C.ulonglong) {
	faviconImages.Lock()
	if channel := faviconImages.active[uint64(id)]; channel != nil {
		select {
		case channel <- faviconImageResult{}:
		default:
		}
		delete(faviconImages.active, uint64(id))
	}
	faviconImages.Unlock()
}
