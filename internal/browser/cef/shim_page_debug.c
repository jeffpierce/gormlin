//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_page_debug.h"

extern int goCefPageDebugEnabled(int browser_id);
extern void goCefPageDebugLifetime(int browser_id, int handle, int kind);
extern void goCefPageDebug(int browser_id, int handle, int kind, shim_page_detail_t* detail,
    int main_frame, cef_string_t* tab_url, cef_string_t* frame_id, cef_string_t* frame_url);

static int debug_browser_id(cef_browser_t* browser) {
  return browser ? browser->get_identifier(browser) : 0;
}

/* Only on the UI thread. A popup may have a profile even before it has an
 * adopted slot. Use that profile even if the opener has already closed. */
static int debug_owner(cef_browser_t* browser, int bid, int* kind) {
  shim_lifecycle_browser_t* entry = shim_lifecycle_find_browser(browser);
  int handle = shim_table_find_by_browser_id(bid);
  if (!handle) handle = shim_popup_opener_handle(bid);
  if (!handle && entry) handle = entry->popup.opener_handle;
  shim_slot_t* slot = handle ? shim_slot_get(handle) : NULL;
  *kind = entry ? entry->kind : slot ? slot->context_kind : 0;
  return handle;
}

void shim_page_debug_lifetime(cef_browser_t* browser, int created) {
  if (!browser) return;
  int kind = 0, bid = debug_browser_id(browser);
  int handle = created ? debug_owner(browser, bid, &kind) : 0;
  if (!created || (handle && shim_kind_is_page(kind))) goCefPageDebugLifetime(bid, handle, kind);
}

static void debug_emit(cef_browser_t* browser, cef_frame_t* frame, int handle, int kind,
    shim_page_detail_t detail) {
  int main_frame = frame ? (frame->is_main(frame) ? 1 : 0) : -1;
  cef_string_userfree_t tab_url = NULL, frame_id = NULL, frame_url = NULL;
  /* IO callers pass their projected kind. Sensitive profiles never read the
   * frame strings for these logs. */
  if (kind == SHIM_CONTEXT_CONTENT) {
    if (frame) {
      frame_id = frame->get_identifier(frame);
      frame_url = frame->get_url(frame);
      if (detail.kind == PAGE_DEBUG_LOAD_END) detail.url = frame_url;
    }
    cef_frame_t* main = browser->get_main_frame(browser);
    if (main) {
      tab_url = main->get_url(main);
      main->base.release(&main->base);
    }
  } else {
    detail.url = detail.text = detail.source = NULL;
  }
  goCefPageDebug(debug_browser_id(browser), handle, kind, &detail, main_frame, tab_url, frame_id, frame_url);
  if (tab_url) p_cef_string_userfree_utf16_free(tab_url);
  if (frame_id) p_cef_string_userfree_utf16_free(frame_id);
  if (frame_url) p_cef_string_userfree_utf16_free(frame_url);
}

int shim_page_debug_ui(cef_browser_t* browser, cef_frame_t* frame, shim_page_detail_t detail) {
  if (!browser || !goCefPageDebugEnabled(0)) return 0;
  int kind = 0, bid = debug_browser_id(browser);
  int handle = debug_owner(browser, bid, &kind);
  if (!handle || !shim_kind_is_page(kind)) return 0;
  debug_emit(browser, frame, handle, kind, detail);
  return 1;
}

int shim_page_debug_io_enabled(cef_browser_t* browser) {
  return browser && goCefPageDebugEnabled(debug_browser_id(browser));
}

void shim_page_debug_io(cef_browser_t* browser, cef_frame_t* frame, shim_page_detail_t detail) {
  int kind = browser ? goCefPageDebugEnabled(debug_browser_id(browser)) : 0;
  if (kind) debug_emit(browser, frame, 0, kind, detail);
}

void shim_page_debug_popup(cef_browser_t* browser, cef_frame_t* frame,
    const cef_string_t* url, int id, int disposition, int gesture, const char* decision, const char* cause) {
  shim_page_debug_ui(browser, frame, (shim_page_detail_t){.kind = PAGE_DEBUG_POPUP, .id = id,
    .url = url, .code = disposition, .flag = gesture, .decision = decision, .cause = cause});
}
