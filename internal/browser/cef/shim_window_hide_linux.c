//go:build linux

#include "shim_internal.h"

/* Unmapped, synced, and read back. A window whose attributes can no longer be
 * read was destroyed, so it is off screen. */
int shim_window_native_hide(uintptr_t native_handle) {
  Display* display = p_cef_get_xdisplay ? p_cef_get_xdisplay() : NULL;
  Window window = (Window)native_handle;
  if (!display || !window) return 0;
  XUnmapWindow(display, window);
  XSync(display, False);
  XWindowAttributes attributes;
  if (!XGetWindowAttributes(display, window, &attributes)) return 1;
  return attributes.map_state == IsUnmapped;
}
