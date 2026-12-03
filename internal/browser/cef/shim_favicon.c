//go:build windows || darwin || linux

/* Page icons: CEF reports the candidate icon URLs of a browser's main page.
 * The first is forwarded as SHIM_EV_FAVICON; Go validates the scheme and
 * decides what the chrome does with it. Callbacks run on the CEF thread. */
#include "shim_internal.h"

static void CEF_CALLBACK on_favicon_urlchange(cef_display_handler_t* self,
                                              cef_browser_t* browser,
                                              cef_string_list_t icon_urls) {
  (void)self;
  int h = shim_table_find_by_browser_id(browser->get_identifier(browser));
  /* CEF handed this callback its own browser reference (display_handler
   * cpptoc); the lookup above was its last use (gormlin_bugs:591). */
  browser->base.release(&browser->base);
  if (h == 0 || icon_urls == NULL) return;
  /* aux=1 tells Go the list could not be read (a missing libcef export or a
   * failed read), which Go logs with the cause; the chrome shows its
   * placeholder either way, never a stale icon from the previous page. */
  cef_string_t first = {0};
  if (p_cef_string_list_size == NULL || p_cef_string_list_value == NULL ||
      (p_cef_string_list_size(icon_urls) > 0 &&
       !p_cef_string_list_value(icon_urls, 0, &first))) {
    shim_emit_event(h, SHIM_EV_FAVICON, NULL, 1);
    return;
  }
  if (p_cef_string_list_size(icon_urls) == 0) {
    shim_emit_event(h, SHIM_EV_FAVICON, NULL, 0);
    return;
  }
  shim_emit_event(h, SHIM_EV_FAVICON, &first, 0);
  if (first.dtor != NULL) first.dtor(first.str);
}

void shim_favicon_install(cef_display_handler_t* handler) {
  if (handler != NULL) handler->on_favicon_urlchange = on_favicon_urlchange;
}
