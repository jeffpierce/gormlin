//go:build windows || linux

#include "shim_views_private.h"
#include "shim_views_raise.h"
#if defined(_WIN32)
#include "shim_secure_capture.h"
#endif

/* Restore is only used on a minimized window: there it returns the window to
 * the size it had before, maximized included. On a maximized or full-screen
 * window restore would end that state, which a raise must not do. Activation
 * is CEF's own (Windows: SetForegroundWindow; Linux: _NET_ACTIVE_WINDOW). */
int shim_views_window_raise(void) {
  int bits;
  if (g_window == NULL || g_window->is_closed(g_window)) return 0;
  bits = SHIM_RAISE_LIVE;
#if defined(_WIN32)
  /* Before the window comes back: Secure content is shown only while the
   * window reads back as excluded from capture. */
  shim_secure_capture_recheck();
#endif
  if (g_window->is_active(g_window)) bits |= SHIM_RAISE_WAS_ACTIVE;
  if (!g_window->base.base.is_visible(&g_window->base.base)) {
    bits |= SHIM_RAISE_WAS_HIDDEN;
    g_window->show(g_window);
  }
  if (g_window->is_minimized(g_window)) {
    bits |= SHIM_RAISE_WAS_MINIMIZED;
    g_window->restore(g_window);
  }
  g_window->bring_to_top(g_window);
#if defined(_WIN32)
  {
    /* The launching process granted this one the foreground right before it
     * handed over; when that grant has lapsed Windows refuses and flashes the
     * taskbar button instead. The refusal is reported, never hidden. */
    HWND hwnd = (HWND)g_window->get_window_handle(g_window);
    if (hwnd != NULL && GetForegroundWindow() != hwnd && !SetForegroundWindow(hwnd))
      bits |= SHIM_RAISE_FOREGROUND_REFUSED;
  }
#endif
  g_window->activate(g_window);
  return bits;
}

int shim_views_window_active(void) {
  if (g_window == NULL || g_window->is_closed(g_window)) return -1;
#if defined(_WIN32)
  {
    HWND hwnd = (HWND)g_window->get_window_handle(g_window);
    if (hwnd != NULL) return GetForegroundWindow() == hwnd ? 1 : 0;
  }
#endif
  return g_window->is_active(g_window) ? 1 : 0;
}
