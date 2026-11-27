//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_page_debug.h"

extern int goCefPageDebugEnabled(int browser_id);

static void release_request_args(cef_browser_t* browser, cef_frame_t* frame,
    cef_request_t* request, cef_response_t* response) {
  if (response) response->base.release(&response->base);
  if (request) request->base.release(&request->base);
  if (frame) frame->base.release(&frame->base);
  if (browser) browser->base.release(&browser->base);
}

void shim_page_debug_redirect(cef_browser_t* browser, cef_frame_t* frame, cef_request_t* request,
    cef_response_t* response, const cef_string_t* target) {
  if (!shim_page_debug_io_enabled(browser)) return;
  cef_string_userfree_t from = request ? request->get_url(request) : NULL;
  shim_page_debug_io(browser, frame, (shim_page_detail_t){.kind = PAGE_DEBUG_REDIRECT,
    .id = request ? request->get_identifier(request) : 0, .url = target, .source = from, .flag = 1,
    .status = response ? response->get_status(response) : 0});
  if (from) p_cef_string_userfree_utf16_free(from);
}

void shim_page_debug_resource_complete(cef_browser_t* browser, cef_frame_t* frame, cef_request_t* request,
    cef_response_t* response, cef_urlrequest_status_t status) {
  int http = response ? response->get_status(response) : 0;
  int error = response ? response->get_error(response) : 0;
  if ((status == UR_SUCCESS && http < 400 && error == 0) || !shim_page_debug_io_enabled(browser)) return;
  cef_string_userfree_t url = request ? request->get_url(request) : NULL;
  shim_page_debug_io(browser, frame, (shim_page_detail_t){.kind = PAGE_DEBUG_RESOURCE_FAILURE,
    .id = request ? request->get_identifier(request) : 0, .url = url, .status = status,
    .code = error, .flag = http});
  if (url) p_cef_string_userfree_utf16_free(url);
}

static void CEF_CALLBACK subframe_redirect(cef_resource_request_handler_t* self, cef_browser_t* browser,
    cef_frame_t* frame, cef_request_t* request, cef_response_t* response, cef_string_t* target) {
  (void)self;
  shim_page_debug_redirect(browser, frame, request, response, target);
  release_request_args(browser, frame, request, response);
}

static void CEF_CALLBACK resource_complete(cef_resource_request_handler_t* self, cef_browser_t* browser,
    cef_frame_t* frame, cef_request_t* request, cef_response_t* response, cef_urlrequest_status_t status,
    int64_t received_content_length) {
  (void)self; (void)received_content_length;
  shim_page_debug_resource_complete(browser, frame, request, response, status);
  release_request_args(browser, frame, request, response);
}

/* IO callbacks share these immutable handlers. Only navigations need redirect
 * receipts. Ordinary subresource requests report completion only on failure. */
static cef_resource_request_handler_t *navigation_handler, *resource_handler;

cef_resource_request_handler_t* shim_page_debug_resource_handler(int navigation) {
  cef_resource_request_handler_t* handler = navigation ? navigation_handler : resource_handler;
  if (handler) handler->base.add_ref(&handler->base);
  return handler;
}

void shim_page_debug_before_browse(cef_browser_t* browser, cef_frame_t* frame,
    cef_request_t* request, int redirect) {
  if (!request || !goCefPageDebugEnabled(0)) return;
  cef_string_userfree_t url = request->get_url(request);
  shim_page_debug_ui(browser, frame, (shim_page_detail_t){.kind = PAGE_DEBUG_BEFORE_BROWSE,
    .url = url, .flag = redirect});
  if (url) p_cef_string_userfree_utf16_free(url);
}

/* The certificate callback supplies a code, with no text or frame. Name the
 * code using the same SDK list that defines cef_errorcode_t. */
static const char* net_error_name(int error) {
  switch (error) {
#define NET_ERROR(label, value) case value: return "ERR_" #label;
#include "include/base/internal/cef_net_error_list.h"
#undef NET_ERROR
    default: return "unknown_net_error";
  }
}

static int CEF_CALLBACK certificate_error(cef_request_handler_t* self, cef_browser_t* browser,
    cef_errorcode_t error, const cef_string_t* url, cef_sslinfo_t* ssl, cef_callback_t* callback) {
  (void)self;
  shim_page_debug_ui(browser, NULL, (shim_page_detail_t){.kind = PAGE_DEBUG_CERT_ERROR,
    .url = url, .code = error, .cause = net_error_name(error)});
  if (ssl) ssl->base.release(&ssl->base);
  if (callback) callback->base.release(&callback->base);
  if (browser) browser->base.release(&browser->base);
  return 0; /* CEF's existing default rejection */
}

static int CEF_CALLBACK open_url_from_tab(cef_request_handler_t* self, cef_browser_t* browser,
    cef_frame_t* frame, const cef_string_t* url, cef_window_open_disposition_t disposition, int gesture) {
  (void)self;
  shim_page_debug_popup(browser, frame, url, 0, disposition, gesture, "cef_default", "open_url_from_tab");
  if (frame) frame->base.release(&frame->base);
  if (browser) browser->base.release(&browser->base);
  return 0; /* CEF's existing default handling */
}

void shim_page_debug_request_hooks(cef_request_handler_t* handler) {
  handler->on_certificate_error = certificate_error;
  handler->on_open_urlfrom_tab = open_url_from_tab;
  navigation_handler = (cef_resource_request_handler_t*)shim_rc_new(sizeof(*navigation_handler));
  resource_handler = (cef_resource_request_handler_t*)shim_rc_new(sizeof(*resource_handler));
  if (navigation_handler) {
    navigation_handler->on_resource_redirect = subframe_redirect;
    navigation_handler->on_resource_load_complete = resource_complete;
  }
  if (resource_handler) resource_handler->on_resource_load_complete = resource_complete;
}
