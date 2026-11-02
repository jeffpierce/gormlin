//go:build windows

#include "shim_internal.h"
#include "shim_content_close_windows.h"

/* CEF's Chrome child-window CloseHostWindow posts WM_CLOSE to GA_ROOT of the page
 * HWND (the shell). Our closes reparent it to a sink first; others are caught at the shell. */

extern void goCefContentCloseDetached(int handle, int outcome, unsigned int win32_error);
extern void goCefContentStrayCloseAbsorbed(int target, int handle, long long age_ms);

#define TEARDOWN_GRACE_MS 2000ULL

static HWND g_sink;
static int g_last_detached;
static int g_operator_close;
static int g_teardown_handle;
static unsigned long long g_teardown_tick;

static LRESULT CALLBACK sink_proc(HWND hwnd, UINT message, WPARAM wparam, LPARAM lparam) {
  if (message == WM_CLOSE) {
    goCefContentStrayCloseAbsorbed(1, g_last_detached, 0);
    return 0;
  }
  return DefWindowProcW(hwnd, message, wparam, lparam);
}

static HWND close_sink(void) {
  static const wchar_t k_class[] = L"GormlinContentCloseSink";
  HINSTANCE instance = GetModuleHandleW(NULL);
  WNDCLASSEXW wc;
  if (g_sink != NULL && IsWindow(g_sink)) return g_sink;
  memset(&wc, 0, sizeof(wc));
  wc.cbSize = sizeof(wc);
  wc.lpfnWndProc = sink_proc;
  wc.hInstance = instance;
  wc.lpszClassName = k_class;
  if (!RegisterClassExW(&wc) && GetLastError() != ERROR_CLASS_ALREADY_EXISTS) return NULL;
  g_sink = CreateWindowExW(WS_EX_TOOLWINDOW | WS_EX_NOACTIVATE, k_class, L"", WS_POPUP,
                           0, 0, 0, 0, NULL, NULL, instance, NULL);
  return g_sink;
}

static void note_teardown(int handle) {
  g_teardown_handle = handle;
  g_teardown_tick = GetTickCount64();
}

/* Moves the content HWND under the sink. Returns 0 (with the cause) when it
 * is still rooted at the shell, so the close must not be issued. */
static int detach(int handle, HWND hwnd, unsigned int* win32_error) {
  HWND sink, focus;
  int was_visible;
  unsigned int err;
  if (hwnd == NULL || !IsWindow(hwnd)) {
    goCefContentCloseDetached(handle, 2, 0);
    return 1;
  }
  sink = close_sink();
  if (sink == NULL) {
    err = GetLastError();
    if (win32_error != NULL) *win32_error = err;
    goCefContentCloseDetached(handle, -1, err);
    return 0;
  }
  if (GetAncestor(hwnd, GA_ROOT) == sink) return 1;
  focus = GetFocus();
  if (focus != NULL && (focus == hwnd || IsChild(hwnd, focus)))
    SetFocus(GetAncestor(hwnd, GA_ROOT));
  was_visible = IsWindowVisible(hwnd) != 0;
  ShowWindow(hwnd, SW_HIDE);
  SetLastError(0);
  SetParent(hwnd, sink);
  if (GetAncestor(hwnd, GA_ROOT) != sink) {
    err = GetLastError();
    if (win32_error != NULL) *win32_error = err;
    if (was_visible) ShowWindow(hwnd, SW_SHOWNA);
    goCefContentCloseDetached(handle, -2, err);
    return 0;
  }
  g_last_detached = handle;
  goCefContentCloseDetached(handle, 1, 0);
  return 1;
}

int shim_close_checked(int handle, unsigned int* win32_error) {
  shim_slot_t* slot;
  cef_browser_t* br;
  cef_browser_host_t* host;
  HWND hwnd;
  int page;
  if (win32_error != NULL) *win32_error = 0;
  if (shim_views_is_handle(handle)) {
    shim_views_request_close(handle);
    return 1;
  }
  br = shim_table_get(handle);
  if (br == NULL) {
    shim_owner_forget(handle);
    return 0;
  }
  slot = shim_slot_get(handle);
  page = slot != NULL && slot->context_kind == 1;
  host = br->get_host(br);
  if (host == NULL) {
    shim_owner_forget(handle);
    return 0;
  }
  hwnd = (HWND)host->get_window_handle(host);
  if (page && !detach(handle, hwnd, win32_error)) {
    host->base.release(&host->base);
    return -1;
  }
  if (page) note_teardown(handle);
  shim_owner_forget(handle);
  /* close_browser alone never completed for an embedded WS_CHILD browser (w5b):
   * the client destroys the window, on this owner thread, after the forced close. */
  host->close_browser(host, 1);
  if (hwnd != NULL) DestroyWindow(hwnd);
  host->base.release(&host->base);
  return 1;
}

void shim_close(int handle) { (void)shim_close_checked(handle, NULL); }

void shim_content_close_operator(int entering) {
  g_operator_close += entering ? 1 : -1;
  if (g_operator_close < 0) g_operator_close = 0;
}

void shim_content_close_teardown(int handle) { note_teardown(handle); }

/* A live page browser whose window is gone or no longer under the shell is
 * mid-teardown; CEF posts the stray WM_CLOSE from inside that teardown. */
static int content_tearing_down(HWND shell) {
  int handle;
  for (handle = shim_table_next(0); handle; handle = shim_table_next(handle)) {
    shim_slot_t* slot = shim_slot_get(handle);
    cef_browser_host_t* host;
    HWND hwnd;
    if (slot == NULL || slot->context_kind != 1 || slot->view != NULL || slot->browser == NULL)
      continue;
    host = slot->browser->get_host(slot->browser);
    if (host == NULL) return handle;
    hwnd = (HWND)host->get_window_handle(host);
    host->base.release(&host->base);
    if (hwnd == NULL || !IsWindow(hwnd) || GetAncestor(hwnd, GA_ROOT) != shell) return handle;
  }
  return 0;
}

int shim_content_close_absorb_shell(HWND shell) {
  unsigned long long now = GetTickCount64();
  int handle;
  if (g_operator_close > 0) return 0;
  handle = content_tearing_down(shell);
  if (handle != 0) {
    goCefContentStrayCloseAbsorbed(2, handle, 0);
    return 1;
  }
  if (g_teardown_tick != 0 && now - g_teardown_tick <= TEARDOWN_GRACE_MS) {
    goCefContentStrayCloseAbsorbed(3, g_teardown_handle, (long long)(now - g_teardown_tick));
    return 1;
  }
  return 0;
}

void shim_content_close_sink_release(void) {
  if (g_sink != NULL && IsWindow(g_sink)) DestroyWindow(g_sink);
  g_sink = NULL;
}
