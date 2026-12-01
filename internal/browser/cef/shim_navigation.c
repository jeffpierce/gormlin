//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_attachment_download.h"
#include "shim_secure.h"
#include <stdint.h>

#define NAV_TEXT_CAP 512
#define NAV_FLAG_USER_GESTURE 1
#define NAV_FLAG_REDIRECT 2
#define NAV_FLAG_MAIN_FRAME 4
#define NAV_FLAG_NAVIGATION 8
typedef struct {
  cef_resource_request_handler_t handler;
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
void shim_responsive_install(cef_request_handler_t* request); /* shim_responsive.c */
static cef_request_handler_t* g_request = NULL;
static cef_frame_handler_t* g_frame = NULL;
static int copy_string(const cef_string_t* src, unsigned short* dst,
                       int* truncated) {
  int n = 0;
  if (truncated != NULL) *truncated = 0;
  if (src == NULL || src->str == NULL || src->length == 0) return 0;
  n = (src->length > NAV_TEXT_CAP) ? NAV_TEXT_CAP : (int)src->length;
  memcpy(dst, src->str, (size_t)n * sizeof(unsigned short));
  if (truncated != NULL && src->length > NAV_TEXT_CAP) *truncated = 1;
  return n;
}
static int copy_userfree(cef_string_userfree_t src, unsigned short* dst,
                         int* truncated) {
  int n = copy_string(src, dst, truncated);
  if (src != NULL && p_cef_string_userfree_utf16_free != NULL)
    p_cef_string_userfree_utf16_free((void*)src);
  return n;
}
static int frame_copy(cef_frame_t* frame, unsigned short* dst,
                      int* truncated) {
  cef_string_userfree_t id;
  if (truncated != NULL) *truncated = 0;
  if (frame == NULL || frame->get_identifier == NULL) return 0;
  id = frame->get_identifier(frame);
  return copy_userfree(id, dst, truncated);
}
static void emit_native(int handle, int phase, int browser_id,
                        uint64_t request_id, int status, int http_status,
                        int transition, int flags, const unsigned short* frame,
                        int frame_len, const unsigned short* url, int url_len,
                        int truncated) {
  goCefNavigation(handle, phase, browser_id,
                  (unsigned long long)request_id, status, http_status,
                  transition, flags, frame, frame_len, url, url_len,
                  truncated);
}
static int frame_is_main(cef_frame_t* frame) {
  return frame != NULL && frame->is_main != NULL && frame->is_main(frame);
}
static int browser_id(cef_browser_t* browser) {
  return browser != NULL && browser->get_identifier != NULL
             ? browser->get_identifier(browser)
             : -1;
}

static int CEF_CALLBACK on_before_browse(cef_request_handler_t* self,
    cef_browser_t* browser, cef_frame_t* frame, cef_request_t* request,
    int user_gesture, int is_redirect) {
  unsigned short frame_id[NAV_TEXT_CAP], url[NAV_TEXT_CAP];
  int frame_len, url_len, trunc_frame = 0, trunc_url = 0;
  uint64_t request_id = 0;
  int transition = 0, flags = NAV_FLAG_MAIN_FRAME;
  int bid, handle;
  (void)self;
  if (shim_artifact_navigation_before_browse(browser, frame, request)) return 1;
  if (shim_app_link_kept(browser, frame, request, user_gesture)) return 1;
  if (!frame_is_main(frame) || request == NULL) return 0;
  bid = browser_id(browser);
  handle = shim_table_find_by_browser_id(bid);
  frame_len = frame_copy(frame, frame_id, &trunc_frame);
  url_len = request->get_url != NULL
                ? copy_userfree(request->get_url(request), url, &trunc_url)
                : 0;
  if (!trunc_url && url_len > 0 &&
      shim_try_start_owned_attachment_download(handle, browser, url, url_len))
    return 1; /* Cancel the frame navigation; the shell context remains live. */
  if (handle != 0 && shim_shell_is_bound(handle) &&
      !shim_utf16_has_prefix(url, url_len, SHELL_URL_PREFIX)) {
    goCefNavigationRefused(handle, 1, url, url_len);
    return 1;
  }
  if (handle != 0 && shim_ext_is_control(handle) &&
      !shim_utf16_has_prefix(url, url_len, EXT_URL_PREFIX)) {
    goCefNavigationRefused(handle, 2, url, url_len);
    return 1;
  }
  if (shim_secure_navigation_refused(handle, bid, url, url_len, trunc_url))
    return 1; /* outside the secure tab's reach: Go shows the block page */
  shim_shell_navigation(handle); /* retire the prior renderer generation */
  shim_page_permission_navigation(bid); /* the next document gets no Allow-once grant */
  if (request->get_identifier != NULL) request_id = request->get_identifier(request);
  if (request->get_transition_type != NULL)
    transition = (int)request->get_transition_type(request);
  if (user_gesture) flags |= NAV_FLAG_USER_GESTURE;
  if (is_redirect) flags |= NAV_FLAG_REDIRECT;
  emit_native(handle, SHIM_NAV_BEFORE_BROWSE, bid, request_id, 0, 0,
              transition, flags, frame_id, frame_len, url, url_len,
              trunc_frame || trunc_url);
  return 0;
}

static void CEF_CALLBACK on_resource_redirect(
    cef_resource_request_handler_t* self, cef_browser_t* browser,
    cef_frame_t* frame, cef_request_t* request, cef_response_t* response,
    cef_string_t* new_url) {
  nav_resource_handler_t* h = (nav_resource_handler_t*)self;
  int trunc = 0;
  (void)browser;
  (void)frame;
  (void)request;
  h->url_len = copy_string(new_url, h->url, &trunc);
  h->truncated |= trunc;
  emit_native(0, SHIM_NAV_RESOURCE_REDIRECT, h->browser_id, h->request_id,
              0, response != NULL && response->get_status != NULL
                    ? response->get_status(response)
                    : 0,
              h->transition, h->flags | NAV_FLAG_REDIRECT, h->frame_id,
              h->frame_len, h->url, h->url_len, h->truncated);
}
static void CEF_CALLBACK on_resource_load_complete(
    cef_resource_request_handler_t* self, cef_browser_t* browser,
    cef_frame_t* frame, cef_request_t* request, cef_response_t* response,
    cef_urlrequest_status_t status, int64_t received_content_length) {
  nav_resource_handler_t* h = (nav_resource_handler_t*)self;
  (void)browser;
  (void)frame;
  (void)request;
  (void)received_content_length;
  emit_native(0, SHIM_NAV_RESOURCE_COMPLETE, h->browser_id, h->request_id,
              (int)status,
              response != NULL && response->get_status != NULL
                  ? response->get_status(response)
                  : 0,
              h->transition, h->flags, h->frame_id, h->frame_len, h->url,
              h->url_len, h->truncated);
}

static cef_resource_request_handler_t* CEF_CALLBACK request_get_resource(
    cef_request_handler_t* self, cef_browser_t* browser, cef_frame_t* frame,
    cef_request_t* request, int is_navigation, int is_download,
    const cef_string_t* request_initiator, int* disable_default_handling) {
  nav_resource_handler_t* h;
  int trunc_frame = 0, trunc_url = 0;
  (void)self, (void)is_download, (void)request_initiator, (void)disable_default_handling;
  if (!is_navigation || !frame_is_main(frame) || request == NULL) return NULL;
  h = (nav_resource_handler_t*)shim_nav_rc_new(
      sizeof(cef_resource_request_handler_t), sizeof(*h));
  if (h == NULL) return NULL;
  h->browser_id = browser_id(browser);
  h->request_id = request->get_identifier != NULL
                      ? request->get_identifier(request)
                      : 0;
  h->transition = request->get_transition_type != NULL
                      ? (int)request->get_transition_type(request)
                      : 0;
  h->flags = NAV_FLAG_MAIN_FRAME | NAV_FLAG_NAVIGATION;
  h->frame_len = frame_copy(frame, h->frame_id, &trunc_frame);
  h->url_len = request->get_url != NULL
                   ? copy_userfree(request->get_url(request), h->url,
                                   &trunc_url)
                   : 0;
  h->truncated = trunc_frame || trunc_url;
  h->handler.on_resource_redirect = on_resource_redirect;
  h->handler.on_resource_load_complete = on_resource_load_complete;
  emit_native(0, SHIM_NAV_RESOURCE_START, h->browser_id, h->request_id, 0,
              0, h->transition, h->flags, h->frame_id, h->frame_len, h->url,
              h->url_len, h->truncated);
  return &h->handler;
}

static void CEF_CALLBACK on_frame_created(cef_frame_handler_t* self,
                                          cef_browser_t* browser,
                                          cef_frame_t* frame) {
  unsigned short frame_id[NAV_TEXT_CAP];
  int trunc = 0, len, bid, handle;
  (void)self;
  if (!frame_is_main(frame)) return;
  bid = browser_id(browser);
  handle = shim_table_find_by_browser_id(bid); /* UI thread only. */
  len = frame_copy(frame, frame_id, &trunc);
  emit_native(handle, SHIM_NAV_FRAME_CREATED, bid, 0, 0, 0, 0,
              NAV_FLAG_MAIN_FRAME, frame_id, len, NULL, 0, trunc);
}

static void CEF_CALLBACK on_frame_destroyed(cef_frame_handler_t* self,
                                             cef_browser_t* browser,
                                             cef_frame_t* frame) {
  (void)self;
  shim_artifact_navigation_frame_destroyed(browser, frame);
}

static void CEF_CALLBACK on_document_available_in_main_frame(
    cef_request_handler_t* self, cef_browser_t* browser) {
  cef_frame_t* frame = NULL;
  unsigned short frame_id[NAV_TEXT_CAP], url[NAV_TEXT_CAP];
  int trunc_frame = 0, trunc_url = 0, frame_len = 0, url_len = 0;
  int bid, handle;
  (void)self;
  bid = browser_id(browser);
  handle = shim_table_find_by_browser_id(bid); /* UI thread only. */
  if (browser != NULL && browser->get_main_frame != NULL)
    frame = browser->get_main_frame(browser);
  if (frame != NULL) {
    frame_len = frame_copy(frame, frame_id, &trunc_frame);
    if (frame->get_url != NULL)
      url_len = copy_userfree(frame->get_url(frame), url, &trunc_url);
  }
  emit_native(handle, SHIM_NAV_DOCUMENT_CREATED, bid, 0, 0, 0, 0,
              NAV_FLAG_MAIN_FRAME, frame_id, frame_len, url, url_len,
              trunc_frame || trunc_url);
  if (frame != NULL) frame->base.release(&frame->base);
}

void shim_native_document_commit(int handle, cef_browser_t* browser,
                                 cef_frame_t* frame,
                                 cef_transition_type_t transition_type) {
  unsigned short frame_id[NAV_TEXT_CAP], url[NAV_TEXT_CAP];
  int trunc_frame = 0, trunc_url = 0, frame_len, url_len, bid;
  cef_string_userfree_t current_url = NULL;
  if (!frame_is_main(frame)) return;
  bid = browser_id(browser);
  frame_len = frame_copy(frame, frame_id, &trunc_frame);
  if (frame->get_url != NULL) current_url = frame->get_url(frame);
  url_len = copy_userfree(current_url, url, &trunc_url);
  emit_native(handle, SHIM_NAV_DOCUMENT_COMMIT, bid, 0, 0, 0,
              (int)transition_type, NAV_FLAG_MAIN_FRAME, frame_id, frame_len,
              url, url_len, trunc_frame || trunc_url);
}

void shim_native_document_error(int handle, cef_browser_t* browser,
                                cef_frame_t* frame, cef_errorcode_t error_code,
                                const cef_string_t* failed_url) {
  unsigned short frame_id[NAV_TEXT_CAP], url[NAV_TEXT_CAP];
  int trunc_frame = 0, trunc_url = 0, frame_len, url_len, bid;
  if (!frame_is_main(frame)) return;
  bid = browser_id(browser);
  frame_len = frame_copy(frame, frame_id, &trunc_frame);
  url_len = copy_string(failed_url, url, &trunc_url);
  emit_native(handle, SHIM_NAV_DOCUMENT_ERROR, bid, 0, (int)error_code, 0,
              0, NAV_FLAG_MAIN_FRAME, frame_id, frame_len, url, url_len,
              trunc_frame || trunc_url);
}

void shim_native_address_change(int handle, cef_browser_t* browser,
                                cef_frame_t* frame, const cef_string_t* url) {
  unsigned short frame_id[NAV_TEXT_CAP], address[NAV_TEXT_CAP];
  int trunc_frame = 0, trunc_url = 0, frame_len, url_len, bid;
  if (!frame_is_main(frame)) return;
  bid = browser_id(browser);
  frame_len = frame_copy(frame, frame_id, &trunc_frame);
  url_len = copy_string(url, address, &trunc_url);
  emit_native(handle, SHIM_NAV_ADDRESS_CHANGE, bid, 0, 0, 0, 0,
              NAV_FLAG_MAIN_FRAME, frame_id, frame_len, address, url_len,
              trunc_frame || trunc_url);
}

static cef_request_handler_t* CEF_CALLBACK get_request_handler(cef_client_t* self) {
  (void)self;
  if (g_request == NULL) return NULL;
  g_request->base.add_ref(&g_request->base);
  return g_request;
}

static cef_frame_handler_t* CEF_CALLBACK get_frame_handler(cef_client_t* self) {
  (void)self;
  if (g_frame == NULL) return NULL;
  g_frame->base.add_ref(&g_frame->base);
  return g_frame;
}

void shim_native_navigation_install(cef_client_t* client) {
  if (g_request == NULL) {
    g_request = (cef_request_handler_t*)shim_rc_new(sizeof(*g_request));
    if (g_request != NULL) {
      g_request->on_before_browse = on_before_browse;
      g_request->get_resource_request_handler = request_get_resource;
      g_request->on_document_available_in_main_frame =
          on_document_available_in_main_frame;
      shim_responsive_install(g_request);
    }
  }
  if (g_frame == NULL) {
    g_frame = (cef_frame_handler_t*)shim_rc_new(sizeof(*g_frame));
    if (g_frame != NULL) {
      g_frame->on_frame_created = on_frame_created;
      g_frame->on_frame_destroyed = on_frame_destroyed;
    }
  }
  if (client != NULL) {
    client->get_request_handler = get_request_handler;
    client->get_frame_handler = get_frame_handler, shim_read_install_client(client);
  }
}
