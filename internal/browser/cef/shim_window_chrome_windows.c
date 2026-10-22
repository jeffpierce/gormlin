//go:build windows

#include "shim_window_chrome_windows.h"
#include <dwmapi.h>

extern void goCefWindowBorderReceipt(shim_window_border_receipt_t* receipt);

/* Windows 11 attributes; older Windows returns E_INVALIDARG. Avoid depending
 * on whether the build SDK happens to name these newer enumeration members. */
enum {
  GORMLIN_DWMWA_BORDER_COLOR = 34,
  GORMLIN_DWMWA_VISIBLE_FRAME_BORDER_THICKNESS = 37
};

static int border_applying;

static int read_bounds(HWND hwnd, RECT* window, RECT* client) {
  return GetWindowRect(hwnd, window) && GetClientRect(hwnd, client);
}

/* Paint policy only: no style changes, frame recalculation, bounds, input,
 * focus, region, activation, or CEF lifetime mutation. Existing native resize
 * hit testing remains owned by CEF's CaptionlessFrameView. */
void shim_window_border_apply(HWND hwnd, int phase) {
  if (border_applying) return;
  border_applying = 1;
  shim_window_border_receipt_t receipt = {0};
  receipt.hwnd = hwnd;
  receipt.owner_thread = GetCurrentThreadId();
  receipt.phase = phase;
  receipt.composition_hr = receipt.set_hr = E_PENDING;
  receipt.width_before_hr = receipt.width_after_hr = E_PENDING;
  receipt.target_valid = hwnd != NULL && IsWindow(hwnd);
  if (receipt.target_valid) {
    receipt.bounds_before_valid = read_bounds(hwnd, &receipt.window_before,
        &receipt.client_before);
    receipt.style_before = GetWindowLongPtrW(hwnd, GWL_STYLE);
    receipt.ex_style_before = GetWindowLongPtrW(hwnd, GWL_EXSTYLE);
    receipt.foreground_before = GetForegroundWindow();
    receipt.focus_before = GetFocus();
    receipt.capture_before = GetCapture();
    receipt.composition_hr = DwmIsCompositionEnabled(&receipt.composition_enabled);
    if (SUCCEEDED(receipt.composition_hr) && receipt.composition_enabled) {
      receipt.width_before_hr = DwmGetWindowAttribute(hwnd,
          GORMLIN_DWMWA_VISIBLE_FRAME_BORDER_THICKNESS, &receipt.width_before,
          sizeof(receipt.width_before));
      COLORREF color_none = (COLORREF)0xFFFFFFFE;
      receipt.set_attempted = 1;
      receipt.set_hr = DwmSetWindowAttribute(hwnd, GORMLIN_DWMWA_BORDER_COLOR,
          &color_none, sizeof(color_none));
      receipt.width_after_hr = DwmGetWindowAttribute(hwnd,
          GORMLIN_DWMWA_VISIBLE_FRAME_BORDER_THICKNESS, &receipt.width_after,
          sizeof(receipt.width_after));
    }
    receipt.bounds_after_valid = read_bounds(hwnd, &receipt.window_after,
        &receipt.client_after);
    receipt.style_after = GetWindowLongPtrW(hwnd, GWL_STYLE);
    receipt.ex_style_after = GetWindowLongPtrW(hwnd, GWL_EXSTYLE);
    receipt.foreground_after = GetForegroundWindow();
    receipt.focus_after = GetFocus();
    receipt.capture_after = GetCapture();
  }
  goCefWindowBorderReceipt(&receipt);
  border_applying = 0;
}

void shim_window_border_message(HWND hwnd, UINT message) {
  /* Reapply only after an actual native theme/composition transition. An
   * activation, hit test, mouse move, or paint does not trigger another call. */
  if (message == WM_THEMECHANGED) shim_window_border_apply(hwnd, 2);
  else if (message == WM_DWMCOMPOSITIONCHANGED) shim_window_border_apply(hwnd, 3);
}
