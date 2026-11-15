//go:build windows || darwin || linux

package cef

/*
#include "shim_viewport.h"
*/
import "C"

import (
	"context"
	"errors"
)

// ContentBoundsContext reads the actual CEF Views content rectangle in DIP.
// It does not resize, reveal, or focus a native surface.
func (h *Host) ContentBoundsContext(ctx context.Context, handle Handle) (Rect, error) {
	result := make(chan Rect, 1)
	read := func() error {
		var x, y, width, height C.int
		if C.shim_viewport_bounds(C.int(handle), &x, &y, &width, &height) == 0 {
			return errors.New("cef: native content bounds unavailable")
		}
		result <- Rect{X: int32(x), Y: int32(y), W: int32(width), H: int32(height)}
		return nil
	}
	var err error
	if ctx != nil && ctx.Value(closePresentationKey{}) != nil {
		err = h.fixedShellPresentation(ctx, handle, read)
	} else {
		err = h.DoContext(ctx, read)
	}
	if err != nil {
		return Rect{}, err
	}
	return <-result, nil
}
