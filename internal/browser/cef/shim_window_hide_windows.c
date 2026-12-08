//go:build windows

#include "shim_internal.h"

/* A destroyed window is off screen. Otherwise it is hidden and asked again. */
int shim_window_native_hide(uintptr_t native_handle) {
  HWND hwnd = (HWND)native_handle;
  if (!hwnd || !IsWindow(hwnd)) return hwnd != NULL;
  ShowWindow(hwnd, SW_HIDE);
  return !IsWindowVisible(hwnd);
}
