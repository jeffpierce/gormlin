#ifndef GORMLIN_SHIM_NAVIGATION_PRIVATE_H
#define GORMLIN_SHIM_NAVIGATION_PRIVATE_H

/* Shared by shim_navigation.c (request and frame handlers, document
 * receipts) and shim_navigation_resource.c (the main-frame resource request
 * handler). Moved verbatim from shim_navigation.c. */
#include "shim_internal.h"
#include "shim_site_policy.h"
#include <stdint.h>

#define NAV_TEXT_CAP 512
#define NAV_FLAG_USER_GESTURE 1
#define NAV_FLAG_REDIRECT 2
#define NAV_FLAG_MAIN_FRAME 4
#define NAV_FLAG_NAVIGATION 8
typedef struct {
  shim_site_handler_t base; /* first: the site check runs on this prefix */
  int browser_id;
  uint64_t request_id;
  int transition;
  int flags;
  unsigned short frame_id[NAV_TEXT_CAP];
  int frame_len;
  unsigned short url[NAV_TEXT_CAP];
  int url_len;
  int truncated;
} nav_resource_handler_t;

/* shim_navigation_resource.c: the request handler's get_resource_request_handler. */
cef_resource_request_handler_t* CEF_CALLBACK shim_nav_resource_request_handler(
    cef_request_handler_t* self, cef_browser_t* browser, cef_frame_t* frame,
    cef_request_t* request, int is_navigation, int is_download,
    const cef_string_t* request_initiator, int* disable_default_handling);

static inline int copy_string(const cef_string_t* src, unsigned short* dst,
                              int* truncated) {
  int n = 0;
  if (truncated != NULL) *truncated = 0;
  if (src == NULL || src->str == NULL || src->length == 0) return 0;
  n = (src->length > NAV_TEXT_CAP) ? NAV_TEXT_CAP : (int)src->length;
  memcpy(dst, src->str, (size_t)n * sizeof(unsigned short));
  if (truncated != NULL && src->length > NAV_TEXT_CAP) *truncated = 1;
  return n;
}
static inline int copy_userfree(cef_string_userfree_t src, unsigned short* dst,
                                int* truncated) {
  int n = copy_string(src, dst, truncated);
  if (src != NULL && p_cef_string_userfree_utf16_free != NULL)
    p_cef_string_userfree_utf16_free((void*)src);
  return n;
}
static inline int frame_copy(cef_frame_t* frame, unsigned short* dst,
                             int* truncated) {
  cef_string_userfree_t id;
  if (truncated != NULL) *truncated = 0;
  if (frame == NULL || frame->get_identifier == NULL) return 0;
  id = frame->get_identifier(frame);
  return copy_userfree(id, dst, truncated);
}
static inline void emit_native(int handle, int phase, int browser_id,
                               uint64_t request_id, int status, int http_status,
                               int transition, int flags, const unsigned short* frame,
                               int frame_len, const unsigned short* url, int url_len,
                               int truncated) {
  goCefNavigation(handle, phase, browser_id,
                  (unsigned long long)request_id, status, http_status,
                  transition, flags, frame, frame_len, url, url_len,
                  truncated);
}
static inline int frame_is_main(cef_frame_t* frame) {
  return frame != NULL && frame->is_main != NULL && frame->is_main(frame);
}
static inline int browser_id(cef_browser_t* browser) {
  return browser != NULL && browser->get_identifier != NULL
             ? browser->get_identifier(browser)
             : -1;
}

#endif
