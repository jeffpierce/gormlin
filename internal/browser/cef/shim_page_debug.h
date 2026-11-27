#ifndef GORMLIN_SHIM_PAGE_DEBUG_H
#define GORMLIN_SHIM_PAGE_DEBUG_H

#include "include/capi/cef_client_capi.h"

enum {
  PAGE_DEBUG_CONSOLE = 1, PAGE_DEBUG_LOAD_ERROR, PAGE_DEBUG_CERT_ERROR,
  PAGE_DEBUG_BEFORE_BROWSE, PAGE_DEBUG_LOAD_END, PAGE_DEBUG_REDIRECT,
  PAGE_DEBUG_RESOURCE_FAILURE, PAGE_DEBUG_POPUP, PAGE_DEBUG_DIALOG,
  PAGE_DEBUG_RENDER_GONE, PAGE_DEBUG_ADDRESS
};

typedef struct {
  int kind, code, status, flag;
  unsigned long long id;
  const cef_string_t *url, *text, *source;
  const char *decision, *cause;
} shim_page_detail_t;

/* UI-thread hooks use the native slot/profile. IO-thread hooks use the
 * browser-ID projection published on creation and removed on close. */
int shim_page_debug_ui(cef_browser_t* browser, cef_frame_t* frame, shim_page_detail_t detail);
void shim_page_debug_lifetime(cef_browser_t* browser, int created);
int shim_page_debug_io_enabled(cef_browser_t* browser);
void shim_page_debug_io(cef_browser_t* browser, cef_frame_t* frame, shim_page_detail_t detail);
void shim_page_debug_popup(cef_browser_t* browser, cef_frame_t* frame,
    const cef_string_t* url, int id, int disposition, int gesture, const char* decision, const char* cause);
void shim_page_debug_request_hooks(cef_request_handler_t* handler);
void shim_page_debug_before_browse(cef_browser_t*, cef_frame_t*, cef_request_t*, int);
cef_resource_request_handler_t* shim_page_debug_resource_handler(int navigation);
void shim_page_debug_redirect(cef_browser_t*, cef_frame_t*, cef_request_t*, cef_response_t*, const cef_string_t*);
void shim_page_debug_resource_complete(cef_browser_t*, cef_frame_t*, cef_request_t*, cef_response_t*, cef_urlrequest_status_t);

#endif
