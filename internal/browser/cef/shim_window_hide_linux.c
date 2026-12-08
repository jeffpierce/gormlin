//go:build linux

#include "shim_internal.h"
#include <X11/Xproto.h>
#include <stdatomic.h>

/* Xlib's error handler is process-wide. Only the two requests on the CEF
 * UI thread belong to this trap, including Xlib's paired GetGeometry
 * request. Send all other errors to the previous handler. */
static _Thread_local Display* hide_display;
static _Thread_local Window hide_window;
static _Thread_local unsigned long unmap_serial, attributes_serial;
static _Thread_local int bad_window, other_error;
static _Atomic(XErrorHandler) previous_handler;

static int window_hide_error(Display* display, XErrorEvent* event) {
  if (display == hide_display && event->resourceid == hide_window &&
      ((event->request_code == X_UnmapWindow && event->serial == unmap_serial) ||
       (event->request_code == X_GetWindowAttributes && event->serial == attributes_serial) ||
       (event->request_code == X_GetGeometry && event->serial == attributes_serial + 1))) {
    if (event->error_code == BadWindow ||
        (event->request_code == X_GetGeometry && event->error_code == BadDrawable))
      bad_window = 1;
    else other_error = 1;
    return 0;
  }
  XErrorHandler previous = atomic_load(&previous_handler);
  return previous ? previous(display, event) : 0;
}

int shim_window_native_hide(uintptr_t native_handle) {
  Display* display = p_cef_get_xdisplay ? p_cef_get_xdisplay() : NULL;
  Window window = (Window)native_handle;
  if (!display || !window) return 0;
  XLockDisplay(display);
  hide_display = display;
  hide_window = window;
  bad_window = other_error = 0;
  XErrorHandler previous = XSetErrorHandler(window_hide_error);
  atomic_store(&previous_handler, previous);
  unmap_serial = NextRequest(display);
  XUnmapWindow(display, window);
  attributes_serial = NextRequest(display);
  XWindowAttributes attributes;
  Status read = XGetWindowAttributes(display, window, &attributes);
  XSync(display, False);
  XErrorHandler displaced = XSetErrorHandler(previous);
  if (displaced != window_hide_error) XSetErrorHandler(displaced);
  hide_display = NULL;
  XUnlockDisplay(display);
  return bad_window || (!other_error && read && attributes.map_state == IsUnmapped);
}
