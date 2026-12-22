//go:build windows

#include "shim_internal.h"
#include "shim_focus_trace_private.h"
#include "shim_views_private.h"
#include "shim_caption_windows.h"
#include "shim_window_chrome_windows.h"
#include "shim_content_close_windows.h"
#include "shim_secure_capture.h"
#include <commctrl.h>

void shim_focus_getmessage_install(void);
void shim_focus_getmessage_uninstall(void);
int shim_resize_message(HWND hwnd, UINT message, WPARAM wparam);
extern void goCefShellWindowNative(uintptr_t hwnd); /* window_identity_windows.go */

/* Observe Explorer's real readiness message on the CEF-owned top-level.
 * The subclass is installed on the same UI thread that creates the window
 * and removes itself when Windows destroys that HWND. */
static UINT taskbar_message;
static HWND taskbar_window;

static LRESULT CALLBACK taskbar_subclass(HWND hwnd, UINT message,
                                         WPARAM wparam, LPARAM lparam,
                                         UINT_PTR id, DWORD_PTR data) {
  (void)id;
  (void)data;
  shim_caption_native_before(hwnd, message, wparam, lparam);
  /* Before the window comes back on screen (restore, maximize, show): Secure
   * content stays only while the exclusion reads back. Alt+Tab or a taskbar
   * click on a window that is already visible shows nothing new; activation
   * checks it then (shim_views_window_activation_changed). */
  if (taskbar_window == hwnd && shim_secure_capture_showing_message(hwnd, message, wparam, lparam))
    shim_secure_capture_recheck();
  if (shim_resize_message(hwnd, message, wparam)) return 0;
  if (message == WM_LBUTTONDOWN && taskbar_window == hwnd && g_shell_handle > 0)
    shim_focus_trace_shell_native_click(g_shell_handle);
  if (message == taskbar_message) goCefTaskbarReady();
  if (message == WM_NCDESTROY) {
    RemoveWindowSubclass(hwnd, taskbar_subclass, 1);
    shim_focus_getmessage_uninstall();
    if (taskbar_window == hwnd) taskbar_window = NULL;
  }
  /* A bare WM_CLOSE from a page browser's teardown must not close the shell. */
  if (shim_content_close_fence(message, wparam)) return 0;
  if (message == WM_CLOSE && shim_content_close_absorb_shell(hwnd)) return 0;
  int operator_close = message == WM_SYSCOMMAND && (wparam & 0xFFF0) == SC_CLOSE;
  if (operator_close) shim_content_close_operator(1);
  LRESULT result = DefSubclassProc(hwnd, message, wparam, lparam);
  if (operator_close) shim_content_close_operator(0);
  shim_window_border_message(hwnd, message);
  shim_caption_native_after(hwnd, message, lparam, result);
  return result;
}

int shim_taskbar_register(void) {
  if (taskbar_message != 0) return 1;
  taskbar_message = RegisterWindowMessageW(L"TaskbarButtonCreated");
  return taskbar_message != 0;
}

int shim_taskbar_watch(void) {
  HWND hwnd = (HWND)(ULONG_PTR)shim_views_window_handle();
  if (taskbar_message == 0 || hwnd == NULL) return 0;
  if (!SetWindowSubclass(hwnd, taskbar_subclass, 1, 0)) return 0;
  taskbar_window = hwnd;
  /* Before the first show: the window's own AppUserModelID and relaunch
   * properties, so the taskbar files it under Gormlin. */
  goCefShellWindowNative((uintptr_t)hwnd);
  shim_window_border_apply(hwnd, 1);
  shim_focus_getmessage_install();
  return 1;
}
