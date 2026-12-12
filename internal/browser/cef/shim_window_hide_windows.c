//go:build windows

#include "shim_internal.h"

/* A destroyed window is off screen. Otherwise it is hidden, and confirmed by
 * its own WS_VISIBLE style bit: IsWindowVisible is false under any hidden
 * ancestor, which says nothing of the window's own show state. */
int shim_window_native_hide(uintptr_t native_handle) {
  HWND hwnd = (HWND)native_handle;
  if (!hwnd || !IsWindow(hwnd)) return hwnd != NULL;
  ShowWindow(hwnd, SW_HIDE);
  return (GetWindowLongPtrW(hwnd, GWL_STYLE) & WS_VISIBLE) == 0;
}
