//go:build windows || darwin

#include "shim_internal.h"

/* A native lifetime/geometry read, independent of DOM/V8 availability and
 * visibility. The target remains the exact content browser, including PDFs
 * and documents that have not established a readable script context. */
int shim_capture_target(int handle, shim_capture_target_t* out) {
  if (!out) return 0;
  memset(out, 0, sizeof(*out));
  shim_slot_t* slot = shim_slot_get(handle);
  if (!slot || slot->retiring || !slot->browser || !shim_kind_is_host_readable(slot->context_kind))
    return 0;
  cef_browser_t* browser = slot->browser;
  int browser_id = slot->browser_id;
  shim_window_readback_t geometry;
  if (!shim_window_readback(handle, &geometry) || !geometry.hwnd ||
      geometry.width <= 0 || geometry.height <= 0) return 0;
  slot = shim_slot_get(handle);
  if (!slot || slot->retiring || slot->browser != browser ||
      slot->browser_id != browser_id) return 0;
  out->browser_id = browser_id;
  out->view = geometry.hwnd;
  out->x = geometry.x; out->y = geometry.y;
  out->width = geometry.width; out->height = geometry.height;
  return 1;
}
