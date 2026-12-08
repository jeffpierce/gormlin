//go:build windows

#include "shim_internal.h"
#include "shim_secure_capture.h"

#define SHIM_WDA_EXCLUDEFROMCAPTURE 0x11

int shim_secure_capture_handle(int handle) {
  shim_slot_t* slot = shim_slot_get(handle);
  if (slot != NULL && slot->context_kind == SHIM_CONTEXT_SECURE) return 1;
  return handle > 0 && shim_profile_for_browser(shim_lifecycle_browser_key(handle)) != 0;
}

int shim_secure_capture_hwnd_gate(HWND window, int handle, int browser_id, int surface) {
  DWORD affinity = 0, native_error = 0;
  int found = window != NULL && IsWindow(window), applied = 0;
  if (found) {
    SetLastError(0);
    applied = SetWindowDisplayAffinity(window, SHIM_WDA_EXCLUDEFROMCAPTURE) != 0;
    if (!applied) native_error = GetLastError();
    if (!GetWindowDisplayAffinity(window, &affinity)) {
      if (native_error == 0) native_error = GetLastError();
      affinity = 0; /* unread is not excluded */
    }
  }
  return goCefSecureCaptureDecide(handle, browser_id, surface, found, applied,
                                  (unsigned int)affinity, (unsigned int)native_error);
}

int shim_secure_capture_top_level_gate(int handle) {
  shim_slot_t* slot = shim_slot_get(handle);
  return shim_secure_capture_hwnd_gate((HWND)(ULONG_PTR)shim_views_window_handle(), handle,
                                       slot != NULL ? slot->browser_id : 0,
                                       SHIM_SECURE_CAPTURE_TOP_LEVEL);
}

static int content_visible(int handle) {
  shim_slot_t* slot = shim_slot_get(handle);
  int visible = 0;
  if (slot == NULL) return 0;
  if (slot->overlay != NULL) return slot->overlay->is_visible(slot->overlay) != 0;
  if (slot->view != NULL) return slot->view->base.is_visible(&slot->view->base) != 0;
  cef_browser_t* browser = shim_table_get(handle);
  cef_browser_host_t* host = browser != NULL ? browser->get_host(browser) : NULL;
  if (host == NULL) return 0;
  HWND hwnd = (HWND)host->get_window_handle(host);
  /* Its own show state, not IsWindowVisible: under a hidden or minimized
   * parent that is false, yet the page comes back with the parent. */
  visible = hwnd != NULL && (GetWindowLongPtrW(hwnd, GWL_STYLE) & WS_VISIBLE) != 0;
  host->base.release(&host->base);
  return visible;
}

int shim_secure_capture_any_visible(void) {
  for (int handle = shim_table_next(0); handle != 0; handle = shim_table_next(handle))
    if (shim_secure_capture_handle(handle) && content_visible(handle)) return 1;
  return 0;
}

int shim_secure_capture_recheck(void) {
  static int running;
  int hidden = 0;
  if (running) return 0; /* a show below can re-enter through the window's messages */
  running = 1;
  for (int handle = shim_table_next(0); handle != 0; handle = shim_table_next(handle)) {
    shim_slot_t* slot = shim_slot_get(handle);
    if (slot == NULL || !shim_secure_capture_handle(handle)) continue;
    int visible = content_visible(handle);
    if (!visible && !slot->capture_wanted_shown) continue;
    if (shim_secure_capture_top_level_gate(handle)) {
      if (!visible) shim_show_native(handle, 1);
    } else {
      /* Fail closed: hidden whatever Windows says about it now; Go asked
       * for it, so it comes back once the gate passes. */
      shim_show_native(handle, 0);
      hidden++;
    }
  }
  running = 0;
  return hidden;
}

/* 1 when message is about to bring hwnd back on screen: a restore or maximize
 * from the system menu or taskbar, a show, or any move out of minimized. */
int shim_secure_capture_showing_message(HWND hwnd, UINT message, WPARAM wparam, LPARAM lparam) {
  if (message == WM_SYSCOMMAND) {
    WPARAM cmd = wparam & 0xFFF0;
    return cmd == SC_RESTORE || cmd == SC_MAXIMIZE;
  }
  if (message == WM_SHOWWINDOW) return wparam != 0;
  if (message == WM_WINDOWPOSCHANGING && lparam != 0) {
    const WINDOWPOS* wp = (const WINDOWPOS*)lparam;
    return (wp->flags & SWP_SHOWWINDOW) != 0 || IsIconic(hwnd);
  }
  return 0;
}

/* A secure popup frame coming back on screen (restore, maximize, show): its
 * exclusion is read back first. On a no its page is hidden at once and the
 * popup is retired; Go tells the operator why on the opener tab. */
void shim_secure_capture_popup_frame_message(HWND frame, int opener_handle, int browser_id,
                                             UINT message, WPARAM wparam, LPARAM lparam) {
  if (browser_id <= 0 || !shim_secure_capture_handle(opener_handle) ||
      !shim_secure_capture_showing_message(frame, message, wparam, lparam)) return;
  if (shim_secure_capture_hwnd_gate(frame, opener_handle, browser_id, SHIM_SECURE_CAPTURE_POPUP_WINDOW))
    return;
  HWND child = GetWindow(frame, GW_CHILD);
  if (child != NULL) ShowWindow(child, SW_HIDE);
  shim_popup_capture_lost(browser_id);
}

int shim_secure_capture_devtools_refused(cef_browser_t* browser, int command) {
  if (browser == NULL || !shim_devtools_command(command)) return 0;
  int id = browser->get_identifier(browser);
  int handle = shim_table_find_by_browser_id(id);
  shim_lifecycle_browser_t* e = shim_lifecycle_find_browser(browser);
  int secure = (handle > 0 && shim_secure_capture_handle(handle)) ||
               (e != NULL && e->kind == SHIM_CONTEXT_SECURE);
  if (!secure) return 0;
  if (handle <= 0) handle = shim_popup_opener_handle(id);
  goCefSecureDevToolsRefused(handle, id, command);
  return 1;
}
