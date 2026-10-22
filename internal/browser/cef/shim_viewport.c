//go:build windows || darwin || linux

#include "shim_views_private.h"
#include "shim_viewport.h"

int shim_browser_live(int handle) { return shim_table_get(handle) != NULL; }

int shim_viewport_bounds(int handle, int* x, int* y, int* width, int* height) {
  shim_slot_t* slot = shim_slot_get(handle);
  if (!slot || slot->retiring || !slot->view || !x || !y || !width || !height)
    return 0;
  cef_rect_t bounds = slot->view->base.get_bounds(&slot->view->base);
  if (bounds.width <= 0 || bounds.height <= 0) return 0;
  *x = bounds.x; *y = bounds.y;
  *width = bounds.width; *height = bounds.height;
  return 1;
}
