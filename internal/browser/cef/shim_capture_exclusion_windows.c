//go:build windows

#include "shim_internal.h"
#include "shim_secure_capture.h"

/* Screen-capture exclusion of the top-level Views window while a secure tab is
 * on stage. Content children inherit their top-level's display affinity.
 * Returns 1 when applied; *readback is the affinity Windows then reports.
 * Returns 2 when sharing again was asked while a secure tab's content is still
 * visible: the window stays excluded (the secure show gate turned it on,
 * shim_secure_capture_windows.c) until that content is hidden. */
int shim_capture_exclusion_set(int on, unsigned int* readback, unsigned int* win32_error) {
  HWND window = (HWND)(ULONG_PTR)shim_views_window_handle();
  DWORD affinity = 0;
  *readback = 0;
  *win32_error = 0;
  if (window == NULL || !IsWindow(window)) return 0;
  if (!on && shim_secure_capture_any_visible()) {
    if (GetWindowDisplayAffinity(window, &affinity)) *readback = (unsigned int)affinity;
    return 2;
  }
  if (!SetWindowDisplayAffinity(window, on ? 0x11 /* WDA_EXCLUDEFROMCAPTURE */ : 0 /* WDA_NONE */)) {
    *win32_error = GetLastError();
    return 0;
  }
  if (!GetWindowDisplayAffinity(window, &affinity)) {
    *win32_error = GetLastError();
    return 0;
  }
  *readback = (unsigned int)affinity;
  if (!on && affinity != 0) {
    *win32_error = ERROR_INVALID_STATE;
    return 0;
  }
  return 1;
}
