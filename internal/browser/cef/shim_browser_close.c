//go:build windows

#include "shim_internal.h"

/* A Views shell close must reach the CEF-owned top-level window. Intercepting
 * it leaves the BrowserView alive, so BeforeClose never arrives and shutdown
 * attempts to tear down CEF while the view still has observers. Content tabs
 * retain their separate close path: closing one must not close the shell. */
int CEF_CALLBACK shim_on_do_close(cef_life_span_handler_t* self,
                                  cef_browser_t* browser) {
  int handle;
  (void)self;
  if (browser == NULL) return 1;
  handle = shim_table_find_by_browser_id(browser->get_identifier(browser));
  /* A popup window is closed by CEF; only tab browsers are closed by the shim. */
  if (handle == 0 && shim_popup_tracked(browser->get_identifier(browser))) return 0;
  if (handle > 0 && shim_views_is_handle(handle) &&
      shim_slot_get(handle)->context_kind == SHIM_CONTEXT_SHELL) return 0;
  return 1;
}
