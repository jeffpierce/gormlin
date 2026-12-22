//go:build windows

#include "shim_internal.h"
#include "shim_secure.h"
#include "shim_popup_frame_lifetime_windows.h"
#include "shim_secure_capture.h"

extern void goCefPopupWindowAdopted(int opener_handle, int browser_id, int matched_by);
extern void goCefPopupWindowClose(int opener_handle, int browser_id, int outcome);

/* Finds only the frame reserved for this exact opener/popup pair and returns
 * it, still hidden, so the caller owns it before anything can show it
 * (shim_popup_frame_show). A missing match remains visible to the lifecycle
 * census owner. */
void* shim_popup_frame_adopt(cef_browser_t* browser, int opener_handle, int opener_id,
                             int* popup_id) {
  cef_browser_host_t* host = browser->get_host(browser);
  HWND hwnd = NULL, root = NULL;
  int match = -1, matched_by = 0, browser_id = browser->get_identifier(browser);
  *popup_id = shim_lifecycle_popup_id(browser);
  if (host != NULL) {
    hwnd = (HWND)host->get_window_handle(host);
    host->base.release(&host->base);
  }
  if (hwnd != NULL) root = GetAncestor(hwnd, GA_ROOT);
  shim_lifecycle_browser_t* entry = shim_lifecycle_find_browser(browser);
  int secure = entry && entry->profile;
  if (*popup_id >= 0)
    for (int i = 0; i < FRAME_PENDING_MAX && match < 0; i++)
      if (g_frames[i].window_token != 0 && g_frames[i].opener_id == opener_id &&
          g_frames[i].popup_id == *popup_id) {
        HWND frame = g_frames[i].frame;
        if (frame != NULL && IsWindow(frame) && (root == frame || (!secure && root == NULL))) {
          match = i;
          matched_by = root != NULL ? 1 : 3;
        } else if (frame != NULL && IsWindow(frame) && GetWindow(frame, GW_CHILD) == NULL) {
          /* This exact frame has no browser child, so it is safe to retire after
           * the current CEF callback; never tear down mismatched visible content. */
          shim_popup_frame_release(frame);
          memset(&g_frames[i], 0, sizeof(g_frames[i]));
        }
      }
  goCefPopupWindowAdopted(opener_handle, browser_id, matched_by);
  if (match < 0) return NULL;
  HWND frame = g_frames[match].frame;
  popup_frame_data_t* data = shim_popup_frame_data(frame);
  if (data != NULL) data->browser_id = browser_id;
  *popup_id = g_frames[match].popup_id;
  memset(&g_frames[match], 0, sizeof(g_frames[match]));
  if (!shim_popup_frame_fit_child(frame)) SetTimer(frame, FRAME_FIT_TIMER, 30, NULL);
  return frame;
}

/* Shows the adopted frame only after checking sign-out and capture. The caller
 * retires an unshown popup without beforeunload. */
int shim_popup_frame_show(void* frame_ptr, cef_browser_t* browser, int opener_handle) {
  HWND frame = (HWND)frame_ptr;
  int browser_id = browser->get_identifier(browser);
  popup_frame_data_t* data = shim_popup_frame_data(frame);
  /* The one native show gate for a popup frame. The sign-out fence answers
   * first: a frame of a profile a sign-out has hidden stays hidden and the
   * profile's forced retirement closes it. The capture check sits right after
   * it, not in a second gate. */
  shim_lifecycle_browser_t* adopted = shim_lifecycle_find_browser(browser);
  if (!shim_profile_show_allowed(adopted != NULL ? adopted->profile : 0) ||
      (data != NULL && !shim_lifecycle_window_show_allowed(data->window_token))) {
    shim_secure_surface_receipt("popup_window", "secure_signed_out", "show_refused",
                                adopted != NULL ? adopted->profile : 0, browser_id, 0);
    return SHIM_POPUP_FRAME_FENCED;
  }
  int secure = (data != NULL && data->profile) || (adopted != NULL && adopted->profile);
  if (secure &&
      !shim_secure_capture_hwnd_gate(frame, opener_handle, browser_id, SHIM_SECURE_CAPTURE_POPUP_WINDOW))
    return SHIM_POPUP_FRAME_REFUSED;
  if (adopted != NULL && !shim_profile_show_allowed(adopted->profile)) {
    shim_secure_surface_receipt("popup_window", "secure_signed_out", "show_refused", adopted->profile, browser_id, 0);
    return SHIM_POPUP_FRAME_FENCED;
  }
  if (data != NULL) data->showing = 1;
  ShowWindow(frame, SW_SHOWNORMAL);
  if (data != NULL) data->showing = 0;
  SetForegroundWindow(frame);
  shim_lifecycle_presented(browser);
  return SHIM_POPUP_FRAME_SHOWN;
}

void shim_popup_frame_title(void* frame, const cef_string_t* title) {
  wchar_t text[256];
  size_t n = title != NULL ? title->length : 0;
  if (frame == NULL) return;
  if (n > 255) n = 255;
  if (n > 0) memcpy(text, title->str, n * sizeof(wchar_t));
  text[n] = 0;
  popup_frame_data_t* data = shim_popup_frame_data((HWND)frame);
  if (data != NULL && data->withheld) memcpy(data->title, text, sizeof(text));
  else SetWindowTextW((HWND)frame, text);
}

void shim_popup_frame_withhold(popup_frame_data_t* data, int withhold) {
  if (data->withheld == withhold) return;
  HWND child = GetWindow(data->frame, GW_CHILD);
  data->withheld = withhold;
  if (withhold) {
    GetWindowTextW(data->frame, data->title, 256);
    SetWindowTextW(data->frame, L"Secure popup");
  } else {
    SetWindowTextW(data->frame, data->title);
  }
  if (child != NULL) ShowWindow(child, withhold ? SW_HIDE : SW_SHOWNA);
  shim_secure_surface_receipt("popup_window", withhold ? "capture_lost" : "capture_protected_again",
                              withhold ? "content_hidden" : "content_shown", data->profile, data->browser_id, 0);
}

/* Destroyed after the current CEF callback returns, never inside it. */
void shim_popup_frame_release(void* frame) {
  popup_frame_data_t* data;
  if (frame == NULL) return;
  data = shim_popup_frame_data((HWND)frame);
  if (data != NULL && data->destroy_posted) return;
  if (PostMessageW((HWND)frame, WM_POPUP_FRAME_DESTROY, 0, 0)) {
    shim_popup_frame_data_destroy_posted(data);
  } else if (data != NULL) {
    shim_popup_frame_data_destroy_pending(data);
    goCefPopupWindowClose(data->opener_handle, data->browser_id, 5);
  }
}

/* Drops pending frames: one aborted popup, or (popup_id < 0) every pending
 * frame of an opener browser or of a tab handle. */
void shim_popup_frame_abort(int opener_id, int popup_id, int opener_handle) {
  for (int i = 0; i < FRAME_PENDING_MAX; i++) {
    pending_frame_t* p = &g_frames[i];
    int hit = p->window_token != 0 &&
              ((opener_handle != 0 && p->opener_handle == opener_handle) ||
               (p->opener_id == opener_id && (popup_id < 0 || p->popup_id == popup_id)));
    if (!hit) continue;
    if (p->frame != NULL) shim_popup_frame_release(p->frame);
    memset(p, 0, sizeof(*p));
  }
}
