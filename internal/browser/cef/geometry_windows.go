//go:build windows

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
)

// WindowReadback is a bounded native composition receipt. The hit chain is
// WindowFromPoint at the child center followed through up to three parents.
type WindowReadback struct {
	HWND, Parent, Prev, Next uintptr
	Hit0, Hit1, Hit2, Hit3   uintptr
	X, Y, Width, Height      int
	RegionType               int
	Visible                  bool
}

type OcclusionRect struct{ X, Y, Width, Height, Radius int }

// WindowReadback reads geometry, parentage, sibling order, visibility, and
// the native hit-test chain on the CEF host thread.
func (h *Host) WindowReadback(handle Handle) (WindowReadback, error) {
	return h.WindowReadbackContext(context.Background(), handle)
}

func (h *Host) WindowReadbackContext(ctx context.Context, handle Handle) (WindowReadback, error) {
	var raw C.shim_window_readback_t
	if err := h.DoContext(ctx, func() error {
		if C.shim_window_readback(C.int(handle), &raw) == 0 {
			return errors.New("cef: native window readback unavailable")
		}
		return nil
	}); err != nil {
		return WindowReadback{}, err
	}
	return WindowReadback{
		HWND: uintptr(raw.hwnd), Parent: uintptr(raw.parent),
		Prev: uintptr(raw.prev), Next: uintptr(raw.next),
		Hit0: uintptr(raw.hit0), Hit1: uintptr(raw.hit1),
		Hit2: uintptr(raw.hit2), Hit3: uintptr(raw.hit3),
		X: int(raw.x), Y: int(raw.y), Width: int(raw.width), Height: int(raw.height),
		RegionType: int(raw.region_type),
		Visible:    raw.visible != 0,
	}, nil
}

func (h *Host) SetWindowOcclusions(handle Handle, rects []OcclusionRect) error {
	const maxNativeInt = int(^uint32(0) >> 1)
	const minNativeInt = -maxNativeInt - 1
	if len(rects) > maxNativeInt {
		return errors.New("cef: window occlusion count exceeds native integer range")
	}
	fitsNativeInt := func(value int) bool { return value >= minNativeInt && value <= maxNativeInt }
	raw := make([]C.shim_occlusion_rect_t, len(rects))
	for i, rect := range rects {
		if !fitsNativeInt(rect.X) || !fitsNativeInt(rect.Y) ||
			!fitsNativeInt(rect.Width) || !fitsNativeInt(rect.Height) ||
			!fitsNativeInt(rect.Radius) {
			return fmt.Errorf("cef: window occlusion %d exceeds native coordinate range", i)
		}
		raw[i].x, raw[i].y = C.int(rect.X), C.int(rect.Y)
		raw[i].width, raw[i].height, raw[i].radius = C.int(rect.Width), C.int(rect.Height), C.int(rect.Radius)
	}
	return h.Do(func() error {
		var ptr *C.shim_occlusion_rect_t
		if len(rects) > 0 {
			ptr = &raw[0]
		}
		// The C boundary clones the temporary Go slice before returning.
		if C.shim_set_window_occlusions(C.int(handle), ptr, C.int(len(rects))) == 0 {
			return errors.New("cef: native window occlusion apply failed")
		}
		return nil
	})
}
