//go:build windows || darwin || linux

#include "shim_internal.h"

/* A navigation, in any frame, to an address whose scheme the engine does not
 * load as a document (linear://, mailto:, zoommtg://) is another application's
 * link. It is cancelled here, at on_before_browse on the UI thread, so the page
 * that asked stays; Go (app_link.go) decides from the full address and tells
 * the host, which offers the registered application to the operator. Left
 * alone, the engine fails such a navigation with ERR_UNKNOWN_URL_SCHEME and
 * the error page replaces the site.
 *
 * owner is the tab the request belongs to: the tab itself, or the opener tab
 * of a page popup; 0 for a browser with no tab (the web-fetch browser). The
 * shell and the extensions control page keep their own navigation pins.
 * new_window is 1 when the page asked for the link in a new tab or window.
 * popup_history (SHIM_POPUP_HISTORY_*) says, for a popup's main frame, whether
 * the popup ever committed a document of its own: a blank one's link is its
 * opener's, and Go closes the popup. */
extern int goCefAppLink(int owner, int browser_id, const unsigned short* url,
                        int url_len, int user_gesture, int main_frame,
                        int new_window, int popup_history,
                        unsigned long long epoch, unsigned long long browser_key,
                        unsigned long long profile, int kind);

/* Only native browser/profile metadata. This deliberately does not assert
 * initiating frame/document provenance, which remains a separate open seam. */
static int app_link_emit(cef_browser_t* browser, int owner, int bid,
    const cef_string_t* url, int gesture, int main, int window, int history) {
  shim_lifecycle_browser_t* source = shim_lifecycle_find_browser(browser);
  return goCefAppLink(owner, bid, (const unsigned short*)url->str,
      (int)url->length, gesture, main, window, history,
      source != NULL ? source->epoch : 0,
      source != NULL ? source->token : 0,
      source != NULL ? source->profile : 0,
      source != NULL ? source->kind : 0);
}

/* The same link opened in a new tab or window (target=_blank, window.open)
 * gets no tab or window: on_before_popup asks here before a popup is counted
 * or a tab slot reserved, and on 1 creates nothing. The link is offered on
 * the opener's tab exactly as a same-tab link is, so no empty tab or window
 * is left behind. opener_handle is the opener's tab (through a popup chain). */
int shim_app_link_popup_kept(cef_browser_t* opener, int opener_handle,
                             const cef_string_t* target_url, int user_gesture) {
  int bid;
  if (opener == NULL || opener->get_identifier == NULL || target_url == NULL ||
      target_url->str == NULL || target_url->length == 0)
    return 0;
  if (opener_handle != 0 && (shim_shell_is_bound(opener_handle) ||
                             shim_ext_is_control(opener_handle)))
    return 0;
  bid = opener->get_identifier(opener);
  return app_link_emit(opener, opener_handle, bid, target_url, user_gesture,
      1, 1, SHIM_POPUP_HISTORY_NONE);
}

int shim_app_link_kept(cef_browser_t* browser, cef_frame_t* frame,
                       cef_request_t* request, int user_gesture) {
  cef_string_userfree_t url;
  int bid, owner, kept, main_frame;
  if (browser == NULL || browser->get_identifier == NULL || request == NULL ||
      request->get_url == NULL)
    return 0;
  bid = browser->get_identifier(browser);
  owner = shim_table_find_by_browser_id(bid);
  if (owner != 0 && (shim_shell_is_bound(owner) || shim_ext_is_control(owner)))
    return 0;
  if (owner == 0) owner = shim_popup_opener_handle(bid);
  url = request->get_url(request);
  if (url == NULL) return 0;
  main_frame = frame != NULL && frame->is_main != NULL && frame->is_main(frame);
  kept = app_link_emit(browser, owner, bid, url, user_gesture, main_frame, 0,
                      main_frame ? shim_popup_history(browser)
                                 : SHIM_POPUP_HISTORY_NONE);
  if (p_cef_string_userfree_utf16_free != NULL)
    p_cef_string_userfree_utf16_free((void*)url);
  return kept;
}
