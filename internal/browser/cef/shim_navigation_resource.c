//go:build windows || darwin || linux

/* Browser-associated page requests use the same site policy. Agent-driven
 * tabs bypass service workers so their fetches return to this browser-scoped
 * request path. Main-frame navigation keeps its start, redirect and completion receipts. These
 * run on CEF's IO thread. CEF hands each callback its own reference to every
 * ref-counted argument (request_handler / resource_request_handler cpptoc);
 * browser and frame may be NULL for requests no browser owns. Each callback
 * releases every one once, on every exit (gormlin_bugs:591). */
#include "shim_navigation_private.h"

static void release_resource_args(cef_browser_t* browser, cef_frame_t* frame,
    cef_request_t* request, cef_response_t* response) {
  if (response != NULL) response->base.release(&response->base);
  if (request != NULL) request->base.release(&request->base);
  if (frame != NULL) frame->base.release(&frame->base);
  if (browser != NULL) browser->base.release(&browser->base);
}

static cef_return_value_t CEF_CALLBACK on_before_resource_load(
    cef_resource_request_handler_t* self, cef_browser_t* browser,
    cef_frame_t* frame, cef_request_t* request, cef_callback_t* callback) {
  (void)self;
  /* CEF invokes this again with the new URL at every resource redirect. */
  int cancel = shim_site_request_blocked(browser, request, SHIM_SITE_RESOURCE);
  if (callback != NULL) callback->base.release(&callback->base);
  release_resource_args(browser, frame, request, NULL);
  return cancel ? RV_CANCEL : RV_CONTINUE;
}

static void CEF_CALLBACK on_resource_redirect(
    cef_resource_request_handler_t* self, cef_browser_t* browser,
    cef_frame_t* frame, cef_request_t* request, cef_response_t* response,
    cef_string_t* new_url) {
  nav_resource_handler_t* h = (nav_resource_handler_t*)self;
  int trunc = 0;
  h->url_len = copy_string(new_url, h->url, &trunc);
  h->truncated |= trunc;
  emit_native(0, SHIM_NAV_RESOURCE_REDIRECT, h->browser_id, h->request_id,
              0, response != NULL && response->get_status != NULL
                    ? response->get_status(response)
                    : 0,
              h->transition, h->flags | NAV_FLAG_REDIRECT, h->frame_id,
              h->frame_len, h->url, h->url_len, h->truncated);
  release_resource_args(browser, frame, request, response);
}

static void CEF_CALLBACK on_resource_load_complete(
    cef_resource_request_handler_t* self, cef_browser_t* browser,
    cef_frame_t* frame, cef_request_t* request, cef_response_t* response,
    cef_urlrequest_status_t status, int64_t received_content_length) {
  nav_resource_handler_t* h = (nav_resource_handler_t*)self;
  (void)received_content_length;
  emit_native(0, SHIM_NAV_RESOURCE_COMPLETE, h->browser_id, h->request_id,
              (int)status,
              response != NULL && response->get_status != NULL
                  ? response->get_status(response)
                  : 0,
              h->transition, h->flags, h->frame_id, h->frame_len, h->url,
              h->url_len, h->truncated);
  release_resource_args(browser, frame, request, response);
}

static cef_resource_request_handler_t* resource_request_handler(
    cef_browser_t* browser, cef_frame_t* frame, cef_request_t* request,
    int observe_navigation) {
  nav_resource_handler_t* h;
  int trunc_frame = 0, trunc_url = 0;
  if (browser == NULL || request == NULL) return NULL;
  int observe_main = observe_navigation && frame_is_main(frame);
  cef_resource_request_handler_t* handler =
      shim_nav_rc_new(sizeof(*handler), observe_main ? sizeof(*h) : sizeof(*handler));
  if (handler == NULL) return NULL;
  handler->on_before_resource_load = on_before_resource_load;
  if (!observe_main) return handler;
  h = (nav_resource_handler_t*)handler;
  handler->on_resource_redirect = on_resource_redirect;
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
  h->handler.on_resource_load_complete = on_resource_load_complete;
  emit_native(0, SHIM_NAV_RESOURCE_START, h->browser_id, h->request_id, 0,
              0, h->transition, h->flags, h->frame_id, h->frame_len, h->url,
              h->url_len, h->truncated);
  return &h->handler;
}

cef_resource_request_handler_t* CEF_CALLBACK shim_nav_resource_request_handler(
    cef_request_handler_t* self, cef_browser_t* browser, cef_frame_t* frame,
    cef_request_t* request, int is_navigation, int is_download,
    const cef_string_t* request_initiator, int* disable_default_handling) {
  (void)self, (void)is_download, (void)request_initiator, (void)disable_default_handling;
  cef_resource_request_handler_t* handler =
      resource_request_handler(browser, frame, request, is_navigation);
  release_resource_args(browser, frame, request, NULL);
  return handler;
}

cef_resource_request_handler_t* CEF_CALLBACK shim_site_resource_handler(
    cef_request_handler_t* self, cef_browser_t* browser, cef_frame_t* frame,
    cef_request_t* request, int is_navigation, int is_download,
    const cef_string_t* request_initiator, int* disable_default_handling) {
  return shim_nav_resource_request_handler(self, browser, frame, request, 0,
      is_download, request_initiator, disable_default_handling);
}

int CEF_CALLBACK shim_site_before_browse(cef_request_handler_t* self,
    cef_browser_t* browser, cef_frame_t* frame, cef_request_t* request,
    int user_gesture, int is_redirect) {
  (void)self; (void)user_gesture;
  int cancel = shim_site_request_blocked(browser, request,
      !frame_is_main(frame) ? SHIM_SITE_FRAME :
      is_redirect ? SHIM_SITE_REDIRECT : SHIM_SITE_NAVIGATION);
  release_resource_args(browser, frame, request, NULL);
  return cancel;
}
