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
 * shell and the extensions control page keep their own navigation pins. */
extern int goCefAppLink(int owner, int browser_id, const unsigned short* url,
                        int url_len, int user_gesture, int main_frame);

int shim_app_link_kept(cef_browser_t* browser, cef_frame_t* frame,
                       cef_request_t* request, int user_gesture) {
  cef_string_userfree_t url;
  int bid, owner, kept;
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
  kept = goCefAppLink(owner, bid, (const unsigned short*)url->str,
                      (int)url->length, user_gesture,
                      frame != NULL && frame->is_main != NULL &&
                          frame->is_main(frame));
  if (p_cef_string_userfree_utf16_free != NULL)
    p_cef_string_userfree_utf16_free((void*)url);
  return kept;
}
