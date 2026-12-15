//go:build darwin

package cef

/*
#include <stdlib.h>
int shim_mac_ax_window_id(int handle, char* out, size_t cap);
*/
import "C"

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/computeruse"
)

func nativeAXTarget(ctx context.Context, h *Host, handle Handle) (platformAXTarget, error) {
	var windowID string
	err := h.DoContext(ctx, func() error {
		buffer := make([]C.char, 128)
		if C.shim_mac_ax_window_id(C.int(handle), &buffer[0], C.size_t(len(buffer))) == 0 {
			return fmt.Errorf("CEF page window identity unavailable")
		}
		windowID = C.GoString(&buffer[0])
		return nil
	})
	if err != nil {
		return platformAXTarget{}, err
	}
	return platformAXTarget{windowID: windowID}, nil
}

func nativeAXSource() string { return "mac_ax" }

func selectPlatformAX(response computeruse.Response, _ platformAXTarget) ([]computeruse.Element, error) {
	return selectDocumentSubtree(response.Elements)
}
