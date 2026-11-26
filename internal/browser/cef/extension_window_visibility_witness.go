//go:build ceftrustedinput && (windows || linux)

package cef

/*
#include "shim_internal.h"

static int extension_window_visible_for_witness(int id) {
  for (shim_lifecycle_browser_t* e = shim_lifecycle_browsers; e; e = e->next) {
    if (e->retired || e->kind != SHIM_CONTEXT_NATIVE_CHROME || !e->browser ||
        e->browser->get_identifier(e->browser) != id) continue;
    cef_browser_host_t* host = e->browser->get_host(e->browser);
    cef_window_handle_t native = host ? host->get_window_handle(host) : 0;
    if (host) host->base.release(&host->base);
    if (!native) return -1;
#if defined(_WIN32)
    HWND root = GetAncestor(native, GA_ROOT);
    return root ? !!IsWindowVisible(root) : -1;
#else
    Display* x11 = p_cef_get_xdisplay ? p_cef_get_xdisplay() : NULL;
    XWindowAttributes attributes;
    return x11 && XGetWindowAttributes(x11, native, &attributes)
        ? attributes.map_state != IsUnmapped : -1;
#endif
  }
  return -1;
}
*/
import "C"

import "fmt"

func (h *Host) extensionWindowVisibleForWitness(id int) (bool, error) {
	var visible C.int
	err := h.Do(func() error {
		visible = C.extension_window_visible_for_witness(C.int(id))
		if visible < 0 {
			return fmt.Errorf("native window unavailable for browser %d", id)
		}
		return nil
	})
	return visible == 1, err
}
