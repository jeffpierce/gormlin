//go:build windows || darwin || linux

#include <stdio.h>

#include "shim_internal.h"
#include "shim_fetch.h"
#include "shim_site_policy.h"

/* TRACE812 is a temporary CI probe: ordered evidence only, no behavior. A line
 * names which witness page a URL is (first, next, blank, other), never the URL
 * itself, so the trace carries no address and no page content. */
static int shim_trace812_suffix(const unsigned short* text, size_t length,
                                const unsigned short* suffix, size_t suffix_length) {
  return length >= suffix_length &&
         memcmp(text + length - suffix_length, suffix, suffix_length * sizeof(suffix[0])) == 0;
}

static const char* shim_trace812_url_class(const cef_string_t* url) {
  static const unsigned short blank[] = {'a', 'b', 'o', 'u', 't', ':', 'b', 'l', 'a', 'n', 'k', 0};
  static const unsigned short first[] = {'/', 'f', 'i', 'r', 's', 't', 0};
  static const unsigned short next[] = {'/', 'n', 'e', 'x', 't', 0};
  const unsigned short* text;
  size_t length;
  if (url == NULL || url->str == NULL) return "other";
  text = (const unsigned short*)url->str;
  length = url->length;
  if (length == 11 && memcmp(text, blank, 11 * sizeof(blank[0])) == 0) return "blank";
  if (shim_trace812_suffix(text, length, first, 6)) return "first";
  if (shim_trace812_suffix(text, length, next, 5)) return "next";
  return "other";
}

static int shim_trace812_browser_id(cef_browser_t* browser) {
  return browser != NULL && browser->get_identifier != NULL
             ? browser->get_identifier(browser)
             : -1;
}

extern void goCefMainLoadingEnded(int handle);

/* Windowless agent captures use the same navigation fence as visible tabs.
 * The fetch client has its own load handlers and never uses the page client's
 * commit callback. */
static void shim_fetch_capture_navigation(cef_browser_t* browser, cef_frame_t* frame) {
  if (browser == NULL || frame == NULL || !frame->is_main(frame)) return;
  shim_slot_t* slot = shim_slot_get(shim_table_find_by_browser_id(browser->get_identifier(browser)));
  if (slot != NULL && slot->context_kind == SHIM_CONTEXT_AGENT)
    ++slot->document_revision;
}

void shim_fetch_capture_committed(cef_browser_t* browser, cef_frame_t* frame, int error,
                                  const cef_string_t* failed_url) {
  shim_fetch_capture_navigation(browser, frame);
  shim_file_frame_committed(browser, frame, error, failed_url);
}

static int CEF_CALLBACK f_before_browse(cef_request_handler_t* self,
    cef_browser_t* browser, cef_frame_t* frame, cef_request_t* request,
    int user_gesture, int is_redirect) {
  (void)self; (void)user_gesture;
  int refused;
  int main = frame != NULL && frame->is_main(frame);
  int trace_browser = shim_trace812_browser_id(browser);
  cef_string_userfree_t trace_url = main && request != NULL ? request->get_url(request) : NULL;
  if (is_redirect) shim_main_navigation_started(browser, frame, request, 1);
  refused = shim_site_request_refused(browser, frame, request, is_redirect) ||
            shim_file_navigation_refused(browser, frame, request);
  if (main)
    fprintf(stderr, "TRACE812 event=before_browse browser=%d url_class=%s refused=%d redirect=%d\n",
            trace_browser, shim_trace812_url_class(trace_url), refused, is_redirect);
  if (trace_url != NULL) p_cef_string_userfree_utf16_free(trace_url);
  if (!refused) shim_fetch_capture_navigation(browser, frame);
  if (!refused && !is_redirect) shim_main_navigation_started(browser, frame, request, 0);
  if (request) request->base.release(&request->base);
  if (frame) frame->base.release(&frame->base);
  if (browser) browser->base.release(&browser->base);
  return refused;
}

static void CEF_CALLBACK f_load_start(cef_load_handler_t* self,
    cef_browser_t* browser, cef_frame_t* frame, cef_transition_type_t transition) {
  (void)self; (void)transition;
  int main = frame != NULL && frame->is_main(frame);
  int trace_browser = shim_trace812_browser_id(browser);
  cef_string_userfree_t trace_url = main ? frame->get_url(frame) : NULL;
  shim_fetch_capture_committed(browser, frame, 0, NULL);
  if (main)
    fprintf(stderr, "TRACE812 event=load_start browser=%d url_class=%s\n",
            trace_browser, shim_trace812_url_class(trace_url));
  if (trace_url != NULL) p_cef_string_userfree_utf16_free(trace_url);
  if (frame) frame->base.release(&frame->base);
  if (browser) browser->base.release(&browser->base);
}

/* The end of every navigation, also one that brought no document. */
static void CEF_CALLBACK f_loading_state(cef_load_handler_t* self,
    cef_browser_t* browser, int is_loading, int can_go_back, int can_go_forward) {
  (void)self; (void)can_go_back; (void)can_go_forward;
  fprintf(stderr, "TRACE812 event=loading_state browser=%d is_loading=%d\n",
          shim_trace812_browser_id(browser), is_loading);
  if (!is_loading && browser != NULL)
    goCefMainLoadingEnded(shim_table_find_by_browser_id(browser->get_identifier(browser)));
  if (browser) browser->base.release(&browser->base);
}

static cef_resource_request_handler_t* CEF_CALLBACK f_resource_request(
    cef_request_handler_t* self, cef_browser_t* browser, cef_frame_t* frame,
    cef_request_t* request, int is_navigation, int is_download,
    const cef_string_t* request_initiator, int* disable_default_handling) {
  (void)self; (void)is_download;
  cef_resource_request_handler_t* handler = NULL;
  if (shim_file_resource_refused(browser, request, is_navigation)) *disable_default_handling = 1;
  else handler = shim_site_handler(browser, frame, is_navigation, request_initiator);
  if (handler == NULL && !*disable_default_handling) handler = shim_file_resource_handler(request);
  if (request) request->base.release(&request->base);
  if (frame) frame->base.release(&frame->base);
  if (browser) browser->base.release(&browser->base);
  return handler; /* NULL: the request context's own handler, if any, is asked next */
}

void shim_fetch_capture_hooks(cef_load_handler_t* load, cef_request_handler_t* request) {
  load->on_load_start = f_load_start;
  load->on_loading_state_change = f_loading_state;
  request->on_before_browse = f_before_browse;
  request->get_resource_request_handler = f_resource_request;
}
