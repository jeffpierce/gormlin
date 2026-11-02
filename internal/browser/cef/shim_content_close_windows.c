//go:build windows

#include "shim_internal.h"
#include "shim_content_close_windows.h"

/* CEF's Chrome child-window close posts WM_CLOSE to GA_ROOT of the page HWND.
 * Each page teardown expects at most one: Gormlin's own close reparents the page
 * under a sink first (sink expectation); any other teardown holds one shell
 * expectation. A WM_CLOSE consumes the oldest; a fence posted at BeforeClose,
 * behind any WM_CLOSE CEF posted, retires an expectation nothing consumed. */

extern void goCefContentCloseDetached(int handle, int outcome, unsigned int win32_error);
extern void goCefContentCloseExpectation(int event, int target, int handle, unsigned int seq,
                                         int origin, unsigned int win32_error);

enum { TARGET_SINK = 1, TARGET_SHELL = 2 };
enum { ORIGIN_GORMLIN_CLOSE = 1, ORIGIN_BEFORE_CLOSE = 2, ORIGIN_LIVE_TEARDOWN = 3 };
enum { EV_ABSORBED = 1, EV_RETIRED = 2, EV_PASSED = 3, EV_UNMATCHED = 4, EV_TABLE_FULL = 5,
       EV_FENCE_FAILED = 6, EV_TARGET_GONE = 7 };

#define EXPECT_MAX 32

typedef struct {
  int handle, target, origin, consumed, fenced;
  unsigned int seq; /* 0: free slot */
} expect_t;

static expect_t g_expect[EXPECT_MAX];
static unsigned int g_seq;
static HWND g_sink;
static UINT g_fence_msg;
static int g_operator_close;

static void report(int event, int target, const expect_t* e, unsigned int win32_error) {
  goCefContentCloseExpectation(event, target, e != NULL ? e->handle : 0, e != NULL ? e->seq : 0,
                               e != NULL ? e->origin : 0, win32_error);
}

static expect_t* expect_for_handle(int handle) {
  for (int i = 0; i < EXPECT_MAX; i++)
    if (g_expect[i].seq != 0 && g_expect[i].handle == handle) return &g_expect[i];
  return NULL;
}

static expect_t* expect_add(int handle, int target, int origin) {
  for (int i = 0; i < EXPECT_MAX; i++) {
    expect_t* e = &g_expect[i];
    if (e->seq != 0) continue;
    memset(e, 0, sizeof(*e));
    if (++g_seq == 0) g_seq = 1;
    e->seq = g_seq;
    e->handle = handle;
    e->target = target;
    e->origin = origin;
    return e;
  }
  expect_t full = {handle, target, origin, 0, 0, 0};
  report(EV_TABLE_FULL, target, &full, 0);
  return NULL;
}

/* The oldest expectation for target that no WM_CLOSE has consumed yet. */
static expect_t* expect_oldest(int target) {
  expect_t* best = NULL;
  for (int i = 0; i < EXPECT_MAX; i++) {
    expect_t* e = &g_expect[i];
    if (e->seq == 0 || e->target != target || e->consumed) continue;
    if (best == NULL || e->seq < best->seq) best = e;
  }
  return best;
}

static UINT fence_message(void) {
  if (g_fence_msg == 0) g_fence_msg = RegisterWindowMessageW(L"GormlinPageCloseFence");
  return g_fence_msg;
}

int shim_content_close_fence(UINT message, WPARAM wparam) {
  if (g_fence_msg == 0 || message != g_fence_msg) return 0;
  for (int i = 0; i < EXPECT_MAX; i++) {
    expect_t* e = &g_expect[i];
    if (e->seq == 0 || e->seq != (unsigned int)wparam || !e->fenced) continue;
    if (!e->consumed) report(EV_RETIRED, e->target, e, 0);
    memset(e, 0, sizeof(*e));
    break;
  }
  return 1;
}

static LRESULT CALLBACK sink_proc(HWND hwnd, UINT message, WPARAM wparam, LPARAM lparam) {
  if (message == WM_CLOSE) {
    expect_t* e = expect_oldest(TARGET_SINK);
    if (e != NULL) e->consumed = 1;
    report(e != NULL ? EV_ABSORBED : EV_UNMATCHED, TARGET_SINK, e, 0);
    return 0; /* the sink lives until CEF shuts down */
  }
  if (shim_content_close_fence(message, wparam)) return 0;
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
  if (expect_for_handle(handle) == NULL) expect_add(handle, TARGET_SINK, ORIGIN_GORMLIN_CLOSE);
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

/* BeforeClose of a windowed page: any WM_CLOSE its teardown posted is already
 * queued, so a fence posted now arrives after it. */
void shim_content_close_teardown(int handle) {
  expect_t* e = expect_for_handle(handle);
  HWND target;
  if (e == NULL) e = expect_add(handle, TARGET_SHELL, ORIGIN_BEFORE_CLOSE);
  if (e == NULL) return;
  target = e->target == TARGET_SINK ? g_sink : (HWND)(ULONG_PTR)shim_views_window_handle();
  e->fenced = 1;
  if (target == NULL || !IsWindow(target)) { /* the window it would reach is gone (shutdown) */
    report(EV_TARGET_GONE, e->target, e, 0);
    memset(e, 0, sizeof(*e));
    return;
  }
  SetLastError(0);
  if (fence_message() == 0 || !PostMessageW(target, g_fence_msg, (WPARAM)e->seq, 0)) {
    report(EV_FENCE_FAILED, e->target, e, GetLastError());
    memset(e, 0, sizeof(*e));
  }
}

/* A live page browser Gormlin did not detach whose window is gone or no longer
 * under the shell is mid-teardown and has no expectation yet. */
static int content_tearing_down(HWND shell) {
  for (int handle = shim_table_next(0); handle; handle = shim_table_next(handle)) {
    shim_slot_t* slot = shim_slot_get(handle);
    cef_browser_host_t* host;
    HWND hwnd;
    if (slot == NULL || slot->context_kind != 1 || slot->view != NULL || slot->browser == NULL ||
        expect_for_handle(handle) != NULL)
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
  expect_t* e;
  int handle;
  if (g_operator_close > 0) return 0;
  e = expect_oldest(TARGET_SHELL);
  if (e == NULL && (handle = content_tearing_down(shell)) != 0)
    e = expect_add(handle, TARGET_SHELL, ORIGIN_LIVE_TEARDOWN);
  if (e == NULL) {
    report(EV_PASSED, TARGET_SHELL, NULL, 0);
    return 0;
  }
  e->consumed = 1;
  report(EV_ABSORBED, TARGET_SHELL, e, 0);
  return 1;
}

void shim_content_close_sink_release(void) {
  if (g_sink != NULL && IsWindow(g_sink)) DestroyWindow(g_sink);
  g_sink = NULL;
  memset(g_expect, 0, sizeof(g_expect));
}
