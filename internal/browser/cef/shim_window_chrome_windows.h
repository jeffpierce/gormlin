#ifndef GORMLIN_SHIM_WINDOW_CHROME_WINDOWS_H
#define GORMLIN_SHIM_WINDOW_CHROME_WINDOWS_H

#include <windows.h>

typedef struct {
  HWND hwnd;
  DWORD owner_thread;
  int phase, target_valid, set_attempted;
  HRESULT composition_hr, set_hr, width_before_hr, width_after_hr;
  BOOL composition_enabled;
  UINT width_before, width_after;
  RECT window_before, window_after, client_before, client_after;
  HWND foreground_before, foreground_after, focus_before, focus_after;
  HWND capture_before, capture_after;
  int bounds_before_valid, bounds_after_valid;
  LONG_PTR style_before, style_after, ex_style_before, ex_style_after;
} shim_window_border_receipt_t;

void shim_window_border_apply(HWND hwnd, int phase);
void shim_window_border_message(HWND hwnd, UINT message);

#endif
