//go:build windows

#include "shim_internal.h"
#include "shim_secure_capture.h"

static const wchar_t frame_class[] = L"GormlinSecureDevTools";
static HWND quarantine;

static void fit_child(HWND frame) {
  HWND child = GetWindow(frame, GW_CHILD);
  RECT rect;
  if (child && GetClientRect(frame, &rect))
    SetWindowPos(child, NULL, 0, 0, rect.right, rect.bottom, SWP_NOZORDER | SWP_NOACTIVATE);
}

static LRESULT CALLBACK frame_proc(HWND hwnd, UINT message, WPARAM wp, LPARAM lp) {
  if (message == WM_NCCREATE) {
    CREATESTRUCTW* create = (CREATESTRUCTW*)lp;
    SetWindowLongPtrW(hwnd, GWLP_USERDATA, (LONG_PTR)create->lpCreateParams);
  }
  shim_lifecycle_browser_t* e = (shim_lifecycle_browser_t*)GetWindowLongPtrW(hwnd, GWLP_USERDATA);
  if (!e) return DefWindowProcW(hwnd, message, wp, lp);
  if (message == WM_SIZE) fit_child(hwnd);
  if (message == WM_CLOSE) {
    if (e->browser && !e->retired) {
      int rc = shim_lifecycle_close(e->token, shim_lifecycle_attempt, 0);
      if (rc <= 0) shim_secure_surface_receipt("devtools_window", "operator_close", "close_failed", e->profile, e->browser_id, rc);
    }
    return 0;
  }
  if (e->presented && !e->close_on_created &&
      shim_secure_capture_showing_message(hwnd, message, wp, lp)) {
    int allowed = shim_profile_show_allowed(e->profile);
    if (!allowed || !shim_secure_capture_hwnd_gate(hwnd, e->popup.opener_handle, e->browser_id,
                                                  SHIM_SECURE_CAPTURE_DEVTOOLS_WINDOW)) {
      /* Keep the child invisible even if Windows continues the frame show. */
      HWND child = GetWindow(hwnd, GW_CHILD);
      if (child) ShowWindow(child, SW_HIDE);
      if (message == WM_WINDOWPOSCHANGING) ((WINDOWPOS*)lp)->flags &= ~SWP_SHOWWINDOW;
      e->close_on_created = 1;
      if (!allowed) shim_secure_surface_receipt("devtools_window", "secure_signed_out", "content_hidden", e->profile, e->browser_id, 0);
      int rc = shim_lifecycle_close(e->token, shim_lifecycle_attempt, SHIM_LIFECYCLE_CLOSE_CAPTURE_LOST);
      if (rc <= 0) shim_secure_surface_receipt("devtools_window", "content_hidden", "close_failed", e->profile, e->browser_id, rc);
      return 0;
    }
  }
  return DefWindowProcW(hwnd, message, wp, lp);
}

int shim_devtools_quarantine_ready(void) {
  if (quarantine) return 1;
  quarantine = CreateWindowExW(0, L"STATIC", L"", WS_POPUP, 0, 0, 1, 1, NULL, NULL, GetModuleHandleW(NULL), NULL);
  if (!quarantine)
    shim_secure_surface_receipt("devtools_window", "native_quarantine_unavailable", "profile_refused", 0, 0, GetLastError());
  return quarantine != NULL;
}

uintptr_t shim_devtools_frame_create(shim_lifecycle_browser_t* e, int* error) {
  HINSTANCE instance = GetModuleHandleW(NULL);
  WNDCLASSW cls = {0};
  cls.hInstance = instance;
  cls.lpfnWndProc = frame_proc;
  cls.lpszClassName = frame_class;
  cls.hCursor = LoadCursorW(NULL, (LPCWSTR)IDC_ARROW);
  if (!RegisterClassW(&cls) && GetLastError() != ERROR_CLASS_ALREADY_EXISTS) {
    *error = GetLastError();
    return 0;
  }
  HWND frame = CreateWindowExW(0, frame_class, L"DevTools", WS_OVERLAPPEDWINDOW | WS_CLIPCHILDREN,
      CW_USEDEFAULT, CW_USEDEFAULT, 1000, 720, NULL, NULL, instance, e);
  if (!frame) *error = GetLastError();
  return (uintptr_t)frame;
}

HWND shim_secure_hidden_parent(void) { return quarantine; }

void shim_devtools_child_info(cef_window_info_t* wi, uintptr_t frame) {
  wi->parent_window = frame ? (HWND)frame : quarantine;
  wi->style = WS_CHILD | WS_VISIBLE | WS_CLIPCHILDREN | WS_CLIPSIBLINGS;
  wi->ex_style = 0;
  wi->bounds = (cef_rect_t){0, 0, 1000, 720};
  wi->runtime_style = CEF_RUNTIME_STYLE_CHROME;
}

void shim_devtools_present(shim_lifecycle_browser_t* e, uintptr_t child) {
  if (e->close_on_created || e->presented) return;
  HWND frame = (HWND)e->devtools_frame;
  if (!frame || GetAncestor((HWND)child, GA_ROOT) != frame) {
    shim_devtools_reject(e, "native_parent_mismatch", 0);
    return;
  }
  if (!shim_profile_show_allowed(e->profile)) {
    shim_devtools_reject(e, "secure_signed_out", 0);
    return;
  }
  if (!shim_secure_capture_hwnd_gate(frame, e->popup.opener_handle, e->browser_id,
                                    SHIM_SECURE_CAPTURE_DEVTOOLS_WINDOW)) {
    e->close_on_created = 1; /* the capture gate wrote the receipt */
    return;
  }
  if (!shim_profile_show_allowed(e->profile)) {
    shim_devtools_reject(e, "secure_signed_out", 0);
    return;
  }
  fit_child(frame);
  ShowWindow(frame, SW_SHOWNORMAL);
  shim_lifecycle_presented(e->browser);
}

void shim_devtools_release(shim_lifecycle_browser_t* e) {
  HWND frame = (HWND)e->devtools_frame;
  if (!frame) return;
  if (IsWindow(frame) && !DestroyWindow(frame)) {
    shim_secure_surface_receipt("devtools_window", "native_destroy_failed", "retirement_pending",
                                e->profile, e->browser_id, GetLastError());
    return;
  }
  e->devtools_frame = 0;
  shim_lifecycle_window_retire(e->root_window_token);
  e->root_window_token = 0;
}

void shim_devtools_stop(void) {
  if (quarantine && !DestroyWindow(quarantine))
    shim_secure_surface_receipt("devtools_window", "native_destroy_failed", "quarantine_retained", 0, 0, GetLastError());
  quarantine = NULL;
}
void shim_devtools_platform_poll(void) {}
