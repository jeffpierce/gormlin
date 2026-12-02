//go:build windows

#include "shim_focus_owner_private.h"
#include "shim_focus_trace_private.h"
#include "shim_page_activation.h"
#include "include/capi/cef_focus_handler_capi.h"

static cef_focus_handler_t* focus_handler;

/* CEF hands each focus callback its own browser reference (focus_handler
 * cpptoc); the handle lookup is its last use, so it is released right after
 * (gormlin_bugs:591). */
static int focus_handle(cef_browser_t* browser) {
  int handle = shim_table_find_by_browser_id(browser->get_identifier(browser));
  browser->base.release(&browser->base);
  return handle;
}

static int CEF_CALLBACK focus_set(cef_focus_handler_t* self,
    cef_browser_t* browser, cef_focus_source_t source) {
  int handle;
  (void)self;
  if (browser == NULL) return 0;
  handle = focus_handle(browser);
  if (handle > 0) shim_focus_trace_browser(handle, 6, (int)source);
  /* A content page the system focuses (click, window activation, traversal,
   * the host's focus of a shown tab) is the operator moving to it; a
   * navigation's own focus request is not. */
  if (handle > 0 && source == FOCUS_SOURCE_SYSTEM) {
    shim_slot_t* slot = shim_slot_get(handle);
    if (slot && !slot->retiring && shim_kind_is_page(slot->context_kind))
      shim_emit_event(handle, SHIM_EV_PAGE_ACTIVATED, NULL,
                      SHIM_PAGE_ACTIVATED_FOCUS);
  }
  return 0;
}

static void CEF_CALLBACK focus_got(cef_focus_handler_t* self,
    cef_browser_t* browser) {
  int handle;
  (void)self;
  if (browser == NULL) return;
  handle = focus_handle(browser);
  if (handle > 0) shim_focus_trace_browser(handle, 7, 0);
}

static cef_focus_handler_t* CEF_CALLBACK get_focus(cef_client_t* client) {
  (void)client;
  focus_handler->base.add_ref(&focus_handler->base);
  return focus_handler;
}

void shim_focus_owner_install_client(cef_client_t* client) {
  if (!focus_handler) {
    focus_handler = shim_rc_new(sizeof(*focus_handler));
    if (!focus_handler) return;
    focus_handler->on_set_focus = focus_set;
    focus_handler->on_got_focus = focus_got;
  }
	if (focus_handler) client->get_focus_handler = get_focus;
}
