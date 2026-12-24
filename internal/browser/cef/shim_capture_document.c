//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_external.h"

/* Which documents a browser shows, answered by the browser process on the CEF
 * UI thread. Every URL here is Chromium's committed URL for a frame; nothing
 * is asked of the renderer or of page script. Go keeps what the answers mean
 * (capture_document.go, file_navigation.go). */

extern void goCefCaptureFrame(uintptr_t collector, int is_main, unsigned short* id,
                              int id_len, unsigned short* url, int url_len);
extern void goCefFileFramesChanged(int handle);
extern void goCefFileMainCommitted(int browser_id, int handle, int file, int failed);
extern void goCefMainNavigationStarted(int handle, int is_redirect, unsigned short* url, int url_len);
extern void goCefMainNavigationAborted(int handle, unsigned short* url, int url_len);
extern int goCefFileNavigationAllowed(int browser_id, int handle, int opener_handle,
                                      int target, unsigned short* url, int url_len);
extern int goCefFileResourceAllowed(int browser_id, unsigned short* url, int url_len);

static void report_frame(cef_frame_t* frame, uintptr_t collector) {
  cef_string_userfree_t id = frame->get_identifier(frame);
  cef_string_userfree_t url = frame->get_url(frame);
  goCefCaptureFrame(collector, frame->is_main(frame),
                    id != NULL ? (unsigned short*)id->str : NULL, id != NULL ? (int)id->length : 0,
                    url != NULL ? (unsigned short*)url->str : NULL, url != NULL ? (int)url->length : 0);
  if (id != NULL) p_cef_string_userfree_utf16_free(id);
  if (url != NULL) p_cef_string_userfree_utf16_free(url);
}

/* Every frame of the browser, or 0: a frame that cannot be named could show
 * anything, so a partial list is no answer. */
static int report_frames(cef_browser_t* browser, uintptr_t collector) {
  cef_string_list_t ids;
  size_t n;
  int complete = 1;
  if (p_cef_string_list_alloc == NULL || p_cef_string_list_size == NULL ||
      p_cef_string_list_value == NULL || p_cef_string_list_free == NULL) return 0;
  ids = p_cef_string_list_alloc();
  if (ids == NULL) return 0;
  browser->get_frame_identifiers(browser, ids);
  n = p_cef_string_list_size(ids);
  for (size_t i = 0; i < n && complete; i++) {
    cef_string_t id;
    cef_frame_t* frame = NULL;
    memset(&id, 0, sizeof(id));
    if (p_cef_string_list_value(ids, i, &id)) frame = browser->get_frame_by_identifier(browser, &id);
    if (id.dtor != NULL) id.dtor(id.str);
    if (frame == NULL) { complete = 0; break; }
    report_frame(frame, collector);
    frame->base.release(&frame->base);
  }
  p_cef_string_list_free(ids);
  return complete;
}

static int document_readable(shim_slot_t* slot) {
  return slot != NULL && !slot->retiring && slot->browser != NULL &&
         (shim_kind_is_host_readable(slot->context_kind) || slot->context_kind == SHIM_CONTEXT_AGENT);
}

unsigned long long shim_capture_document(int handle, uintptr_t collector) {
  shim_slot_t* slot = shim_slot_get(handle);
  if (!document_readable(slot)) return 0;
  if (!report_frames(slot->browser, collector)) return 1;
  return slot->document_revision + 2;
}

static int file_url(const cef_string_t* url) {
  static const char* const prefixes[] = {"file:", "view-source:file:"};
  if (url == NULL || url->str == NULL) return 0;
  for (size_t p = 0; p < sizeof(prefixes) / sizeof(prefixes[0]); p++) {
    size_t i = 0;
    for (; prefixes[p][i] != 0 && i < url->length; i++) {
      unsigned int c = url->str[i];
      if (c >= 'A' && c <= 'Z') c += 'a' - 'A';
      if (c != (unsigned char)prefixes[p][i]) break;
    }
    if (prefixes[p][i] == 0) return 1;
  }
  return 0;
}

void shim_main_navigation_started(cef_browser_t* browser, cef_frame_t* frame,
                                  cef_request_t* request, int is_redirect) {
  cef_string_userfree_t url;
  if (browser == NULL || frame == NULL || request == NULL || !frame->is_main(frame) ||
      !browser->is_loading(browser)) return;
  url = request->get_url(request);
  goCefMainNavigationStarted(shim_table_find_by_browser_id(browser->get_identifier(browser)), is_redirect,
                             url != NULL ? (unsigned short*)url->str : NULL, url != NULL ? (int)url->length : 0);
  if (url != NULL) p_cef_string_userfree_utf16_free(url);
}

void shim_file_frame_committed(cef_browser_t* browser, cef_frame_t* frame, int error,
                               const cef_string_t* failed_url) {
  shim_slot_t* slot;
  cef_string_userfree_t url;
  int id, file;
  if (browser == NULL || frame == NULL) return;
  id = browser->get_identifier(browser);
  slot = shim_slot_get(shim_table_find_by_browser_id(id));
  if (!document_readable(slot)) return;
  url = frame->get_url(frame);
  file = file_url(url);
  if (url != NULL) p_cef_string_userfree_utf16_free(url);
  /* An aborted navigation (superseded, stopped, a download) replaced nothing. */
  if (error != ERR_ABORTED && frame->is_main(frame)) goCefFileMainCommitted(id, slot->handle, file, error != 0);
  /* Its end is no end of loading while the page itself still loads something. */
  if (error == ERR_ABORTED && frame->is_main(frame))
    goCefMainNavigationAborted(slot->handle, failed_url != NULL ? (unsigned short*)failed_url->str : NULL,
                               failed_url != NULL ? (int)failed_url->length : 0);
  if (file) slot->file_frames_seen = 1;
  if (!slot->file_frames_seen) return; /* a browser that never showed a file has nothing to track */
  goCefFileFramesChanged(slot->handle);
}

int shim_file_url_refused(cef_browser_t* browser, const cef_string_t* url, int target) {
  int id, handle;
  shim_slot_t* slot;
  if (browser == NULL || !file_url(url)) return 0;
  id = browser->get_identifier(browser);
  handle = shim_table_find_by_browser_id(id);
  slot = handle != 0 ? shim_slot_get(handle) : NULL;
  return !goCefFileNavigationAllowed(id, handle, slot != NULL ? slot->popup_opener : shim_popup_opener_handle(id),
                                     target, (unsigned short*)url->str, (int)url->length);
}

int shim_file_navigation_refused(cef_browser_t* browser, cef_frame_t* frame, cef_request_t* request) {
  cef_string_userfree_t url;
  int refused;
  if (request == NULL) return 0;
  url = request->get_url(request);
  refused = shim_file_url_refused(browser, url, frame == NULL || frame->is_main(frame)
                                                   ? SHIM_FILE_MAIN_FRAME : SHIM_FILE_SUBFRAME);
  if (url != NULL) p_cef_string_userfree_utf16_free(url);
  return refused;
}
/* CEF's IO thread, where no slot may be read: Go knows this browser id from the
 * file: navigation that made the page. A page can only load a file as an image,
 * style or script when it is a file itself. */
int shim_file_resource_refused(cef_browser_t* browser, cef_request_t* request, int is_navigation) {
  cef_string_userfree_t url;
  int refused;
  if (browser == NULL || request == NULL || is_navigation) return 0;
  url = request->get_url(request);
  refused = file_url(url) && !goCefFileResourceAllowed(browser->get_identifier(browser),
                                                       (unsigned short*)url->str, (int)url->length);
  if (url != NULL) p_cef_string_userfree_utf16_free(url);
  return refused;
}

/* CEF's IO thread: a gated page's file comes from the handle the gate opened. */
static cef_resource_handler_t* CEF_CALLBACK file_resource(cef_resource_request_handler_t* self,
    cef_browser_t* browser, cef_frame_t* frame, cef_request_t* request) {
  cef_resource_handler_t* handler = NULL;
  cef_string_userfree_t url = request != NULL ? request->get_url(request) : NULL;
  int served = browser != NULL && file_url(url);
  (void)self;
  if (url != NULL) p_cef_string_userfree_utf16_free(url);
  if (served) handler = shim_external_file(browser->get_identifier(browser), request); /* takes request */
  else if (request != NULL) request->base.release(&request->base);
  if (frame != NULL) frame->base.release(&frame->base);
  if (browser != NULL) browser->base.release(&browser->base);
  return handler;
}

void shim_file_serve(cef_resource_request_handler_t* handler) {
  handler->get_resource_handler = file_resource;
}

cef_resource_request_handler_t* shim_file_resource_handler(cef_request_t* request) {
  cef_resource_request_handler_t* handler = NULL;
  cef_string_userfree_t url = request != NULL ? request->get_url(request) : NULL;
  if (file_url(url)) {
    handler = (cef_resource_request_handler_t*)shim_nav_rc_new(sizeof(*handler), sizeof(*handler));
    if (handler != NULL) shim_file_serve(handler);
  }
  if (url != NULL) p_cef_string_userfree_utf16_free(url);
  return handler;
}
