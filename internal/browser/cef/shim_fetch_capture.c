//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_fetch.h"

/* Windowless agent captures use the same navigation fence as visible tabs.
 * The fetch client has its own load handlers and never uses the page client's
 * commit callback. */
void shim_fetch_capture_navigation(cef_browser_t* browser, cef_frame_t* frame) {
  if (browser == NULL || frame == NULL || !frame->is_main(frame)) return;
  shim_slot_t* slot = shim_slot_get(shim_table_find_by_browser_id(browser->get_identifier(browser)));
  if (slot != NULL && slot->context_kind == SHIM_CONTEXT_AGENT)
    ++slot->document_revision;
}

static int CEF_CALLBACK f_before_browse(cef_request_handler_t* self,
    cef_browser_t* browser, cef_frame_t* frame, cef_request_t* request,
    int user_gesture, int is_redirect) {
  (void)self; (void)user_gesture; (void)is_redirect;
  int refused = shim_file_navigation_refused(browser, request);
  if (!refused) shim_fetch_capture_navigation(browser, frame);
  if (request) request->base.release(&request->base);
  if (frame) frame->base.release(&frame->base);
  if (browser) browser->base.release(&browser->base);
  return refused;
}

static void CEF_CALLBACK f_load_start(cef_load_handler_t* self,
    cef_browser_t* browser, cef_frame_t* frame, cef_transition_type_t transition) {
  (void)self; (void)transition;
  shim_fetch_capture_navigation(browser, frame);
  shim_file_frame_committed(browser, frame);
  if (frame) frame->base.release(&frame->base);
  if (browser) browser->base.release(&browser->base);
}

void shim_fetch_capture_hooks(cef_load_handler_t* load, cef_request_handler_t* request) {
  load->on_load_start = f_load_start;
  request->on_before_browse = f_before_browse;
}
