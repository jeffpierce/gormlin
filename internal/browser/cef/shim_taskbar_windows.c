//go:build windows

#include "shim_internal.h"
#include "shim_focus_trace_private.h"
#include "shim_views_private.h"
#include "shim_caption_windows.h"
#include "shim_window_chrome_windows.h"
#include <commctrl.h>

void shim_focus_getmessage_install(void);
void shim_focus_getmessage_uninstall(void);
int shim_resize_message(HWND hwnd, UINT message, WPARAM wparam);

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
  if (shim_resize_message(hwnd, message, wparam)) return 0;
  if (message == WM_LBUTTONDOWN && taskbar_window == hwnd && g_shell_handle > 0)
    shim_focus_trace_shell_native_click(g_shell_handle);
  if (message == taskbar_message) goCefTaskbarReady();
  if (message == WM_NCDESTROY) {
    RemoveWindowSubclass(hwnd, taskbar_subclass, 1);
    shim_focus_getmessage_uninstall();
    if (taskbar_window == hwnd) taskbar_window = NULL;
  }
  LRESULT result = DefSubclassProc(hwnd, message, wparam, lparam);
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
  shim_window_border_apply(hwnd, 1);
  shim_focus_getmessage_install();
  return 1;
}
