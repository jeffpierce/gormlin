//go:build linux

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"context"
	"fmt"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/computeruse"
)

func nativeAXTarget(ctx context.Context, h *Host, handle Handle) (platformAXTarget, error) {
	var target platformAXTarget
	err := h.DoContext(ctx, func() error {
		var native C.shim_capture_target_t
		if C.shim_capture_target(C.int(handle), &native) == 0 {
			return fmt.Errorf("CEF X11 browser target unavailable")
		}
		if native.native_child == 0 {
			return fmt.Errorf("CEF X11 shell or browser window unavailable")
		}
		target = platformAXTarget{
			windowID:         strconv.FormatUint(uint64(native.native_child), 10),
			geometryRevision: uint64(native.geometry_revision),
		}
		return nil
	})
	return target, err
}

func nativeAXSource() string { return "linux_atspi" }

func selectPlatformAX(response computeruse.Response, target platformAXTarget) ([]computeruse.Element, error) {
	if response.Window == nil || response.Window.ID != target.windowID {
		return nil, fmt.Errorf("AT-SPI response did not match the requested X11 child")
	}
	// The Linux worker starts its walk at the page document.
	return response.Elements, nil
}
