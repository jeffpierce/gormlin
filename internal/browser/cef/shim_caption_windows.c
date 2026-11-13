//go:build windows

#include "shim_internal.h"
#include "shim_caption_windows.h"
#include <stdint.h>

extern void goCefCaptionRegions(int handle, int browser_id, int count,
    int draggable, int excluded, unsigned long long fingerprint,
    int* sample, int sample_count, int x, int y, int width, int height,
    int same_window);
extern void goCefCaptionNative(unsigned int message, long long detail,
    int x, int y, int left_down, unsigned long long capture,
    unsigned long long target);
extern void goCefCaptionRegionsRejected(int handle, int browser_id,
    unsigned long long count);

void shim_caption_regions_rejected(int handle, int browser_id, size_t count) {
  goCefCaptionRegionsRejected(handle, browser_id, (unsigned long long)count);
}

/* Copy bounded geometry before crossing into Go; never retain CEF vectors. */
void shim_caption_regions(int handle, int browser_id, size_t count,
    const cef_draggable_region_t* regions, const cef_rect_t* view_bounds,
    int same_window) {
  int sample[8 * 5], sampled = 0, draggable = 0, excluded = 0;
  uint64_t fingerprint = UINT64_C(14695981039346656037);
  if (count > 256 || (count && !regions) || !view_bounds) return;
  for (size_t i = 0; i < count; ++i) {
    int values[5] = {regions[i].bounds.x, regions[i].bounds.y,
        regions[i].bounds.width, regions[i].bounds.height,
        regions[i].draggable != 0};
    if (values[4]) ++draggable;
    else ++excluded;
    for (int j = 0; j < 5; ++j) {
      fingerprint ^= (uint32_t)values[j];
      fingerprint *= UINT64_C(1099511628211);
      if (i < 8) sample[i * 5 + j] = values[j];
    }
    if (i < 8) ++sampled;
  }
  goCefCaptionRegions(handle, browser_id, (int)count, draggable, excluded,
      fingerprint, sample, sampled, view_bounds->x, view_bounds->y,
      view_bounds->width, view_bounds->height, same_window);
}

static void observe_native(HWND hwnd, UINT message, long long detail,
    POINT point) {
  goCefCaptionNative(message, detail, point.x, point.y,
      (GetAsyncKeyState(VK_LBUTTON) & 0x8000) != 0,
      (unsigned long long)(ULONG_PTR)GetCapture(),
      (unsigned long long)(ULONG_PTR)hwnd);
}

void shim_caption_native_before(HWND hwnd, UINT message, WPARAM wparam,
    LPARAM lparam) {
  POINT point = {(short)LOWORD(lparam), (short)HIWORD(lparam)};
  if (message == WM_NCLBUTTONDOWN || message == WM_NCLBUTTONUP) {
    observe_native(hwnd, message, (long long)wparam, point);
  } else if (message == WM_SYSCOMMAND &&
      ((wparam & 0xfff0) == SC_MOVE || (wparam & 0xfff0) == SC_SIZE)) {
    observe_native(hwnd, message, (long long)wparam, point);
  } else if (message == WM_ENTERSIZEMOVE || message == WM_EXITSIZEMOVE ||
      message == WM_CAPTURECHANGED || message == WM_NCDESTROY) {
    /* These messages do not carry a pointer coordinate. */
    point.x = point.y = 0;
    observe_native(hwnd, message,
        message == WM_CAPTURECHANGED ? (long long)(ULONG_PTR)lparam : 0, point);
  }
}

void shim_caption_native_after(HWND hwnd, UINT message, LPARAM lparam,
    LRESULT result) {
  if (message == WM_NCHITTEST) {
    POINT point = {(short)LOWORD(lparam), (short)HIWORD(lparam)};
    observe_native(hwnd, message, (long long)result, point);
  }
}

/* WM_NCLBUTTONDOWN is posted to the window under the cursor, so an edge or
 * caption press over a shell child never reaches the top-level subclass. The
 * WH_GETMESSAGE hook reports those removed messages here; input is unchanged. */
void shim_caption_nonclient_child(const MSG* message) {
  HWND shell;
  if (message->message != WM_NCLBUTTONDOWN && message->message != WM_NCLBUTTONUP)
    return;
  shell = (HWND)(ULONG_PTR)shim_views_window_handle();
  if (shell == NULL || message->hwnd == NULL || message->hwnd == shell ||
      !IsChild(shell, message->hwnd))
    return;
  shim_caption_native_before(message->hwnd, message->message, message->wParam,
      message->lParam);
}

/* Existing WH_GETMESSAGE observation, after content HWNDs are excluded.
 * Map only this removed shell message's point; no hit-test/input is issued. */
void shim_caption_client_down(HWND hwnd, LPARAM lparam) {
  POINT point = {(short)LOWORD(lparam), (short)HIWORD(lparam)};
  if (!ClientToScreen(hwnd, &point)) return;
  observe_native(hwnd, WM_LBUTTONDOWN, 0, point);
}
