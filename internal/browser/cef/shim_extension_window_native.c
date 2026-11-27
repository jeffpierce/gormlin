//go:build windows || darwin || linux

#include "shim_views_private.h"

#if defined(__APPLE__)
int shim_mac_extension_same_window(cef_window_handle_t first, cef_window_handle_t second);
int shim_mac_extension_window_visibility(cef_window_handle_t native,
    cef_window_handle_t shell, int visible);
#endif

int shim_extension_same_window(cef_window_handle_t first, cef_window_handle_t second) {
  if (!first || !second) return 0;
#if defined(_WIN32)
  return GetAncestor(first, GA_ROOT) == GetAncestor(second, GA_ROOT);
#elif defined(__APPLE__)
  return shim_mac_extension_same_window(first, second);
#else
  return first == second;
#endif
}

int shim_extension_native_visibility(cef_window_handle_t native,
    cef_window_handle_t shell, int visible) {
  if (!native || native == shell) return 0;
#if defined(_WIN32)
  HWND root = GetAncestor(native, GA_ROOT);
  if (!root || root == GetAncestor(shell, GA_ROOT)) return 0;
  ShowWindow(root, visible ? SW_SHOWNOACTIVATE : SW_HIDE);
  return !!IsWindowVisible(root) == visible;
#elif defined(__APPLE__)
  return shim_mac_extension_window_visibility(native, shell, visible);
#elif defined(__linux__)
  Display* x11 = p_cef_get_xdisplay ? p_cef_get_xdisplay() : NULL;
  XWindowAttributes attributes;
  if (!x11 || !XGetWindowAttributes(x11, native, &attributes)) return 0;
  if (visible) XMapWindow(x11, native);
  else XUnmapWindow(x11, native);
  return XGetWindowAttributes(x11, native, &attributes) &&
      (attributes.map_state != IsUnmapped) == visible;
#endif
}
