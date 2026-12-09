#ifndef GORMLIN_SHIM_SITE_POLICY_H
#define GORMLIN_SHIM_SITE_POLICY_H

enum {
  SHIM_SITE_NAVIGATION, SHIM_SITE_FRAME, SHIM_SITE_REDIRECT, SHIM_SITE_RESOURCE,
  SHIM_SITE_POPUP
};
extern int goCefSiteBlocked(int browser_id, int kind,
                            unsigned short* url, int length);

#ifdef CEF_SHIM_INTERNAL_H
static inline int shim_site_blocked(cef_browser_t* browser,
                                    const cef_string_t* url, int kind) {
  return browser != NULL && url != NULL && url->str != NULL && url->length > 0 &&
      goCefSiteBlocked(browser->get_identifier(browser), kind,
                       url->str, (int)url->length);
}

static inline int shim_site_request_blocked(cef_browser_t* browser,
                                            cef_request_t* request, int kind) {
  if (browser == NULL || request == NULL) return 0;
  cef_string_userfree_t url = request->get_url(request);
  int blocked = shim_site_blocked(browser, url, kind);
  if (url != NULL) p_cef_string_userfree_utf16_free(url);
  return blocked;
}

int CEF_CALLBACK shim_site_before_browse(cef_request_handler_t* self,
    cef_browser_t* browser, cef_frame_t* frame, cef_request_t* request,
    int user_gesture, int is_redirect);
cef_resource_request_handler_t* CEF_CALLBACK shim_site_resource_handler(
    cef_request_handler_t* self, cef_browser_t* browser, cef_frame_t* frame,
    cef_request_t* request, int is_navigation, int is_download,
    const cef_string_t* request_initiator, int* disable_default_handling);
#endif
#endif
