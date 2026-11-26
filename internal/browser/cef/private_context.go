//go:build windows || darwin || linux

package cef

/* #include <stdint.h> */
import "C"

import (
	"context"
	"errors"
)

var ErrPrivateContextUnavailable = errors.New("private_context_unavailable")

// CreatePrivateBrowserTicket creates a page in the current in-memory private session.
func (h *Host) CreatePrivateBrowserTicket(ctx context.Context, url string, r Rect) *CreationTicket {
	return h.createOwnedBrowser(ctx, nil, PrivateContext, url, r)
}

func (h *Host) CreatePrivateBrowser(url string, r Rect) (Handle, error) {
	observation, err := h.CreatePrivateBrowserTicket(context.Background(), url, r).Wait(context.Background())
	if err != nil {
		return 0, err
	}
	if !observation.Created {
		return 0, ErrPrivateContextUnavailable
	}
	return observation.Handle, nil
}

//export goCefPrivatePopupRefused
func goCefPrivatePopupRefused(handle, popupID C.int) {
	if h := getActiveHost(); h != nil {
		h.log.Warn("browser private popup refused", "module", moduleBrowser, "receipt", true,
			"opener_handle", int(handle), "popup_id", int(popupID), "cause", "opener_isolation_unavailable")
	}
}

//export goCefPrivateSession
func goCefPrivateSession(started C.int, tabs C.uint, elapsedMS C.ulonglong) {
	h := getActiveHost()
	if h == nil {
		return
	}
	if started != 0 {
		h.log.Info("browser private session started", "module", moduleBrowser, "receipt", true,
			"tab_count", uint(tabs), "elapsed_ms", uint64(elapsedMS))
		return
	}
	h.log.Info("browser private session discarded", "module", moduleBrowser, "receipt", true,
		"tab_count", 0, "peak_tab_count", uint(tabs), "elapsed_ms", uint64(elapsedMS))
}
