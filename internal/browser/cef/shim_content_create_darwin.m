//go:build darwin

#import <AppKit/AppKit.h>
#include "shim_views_private.h"
#include "shim_presentation_mac.h"

int shim_mac_content_create(int x, int y, int w, int h,
    const unsigned short* url, int len) {
  shim_creation_begin();
  if (![NSThread isMainThread])
    return shim_creation_fail("mac_content_create_requires_main_thread");
  if (!g_window) return shim_creation_fail("shell_window_unavailable");
  if (!p_cef_browser_host_create_browser_sync)
    return shim_creation_fail("cef_browser_create_api_unavailable");
  cef_request_context_t* context = shim_context_for_kind(1);
  NSView* shell = (NSView*)g_window->get_window_handle(g_window);
  if (!context) return shim_creation_fail("browser_context_unavailable");
  if (!shell || ![shell window])
    return shim_creation_fail("shell_native_view_unavailable");
  /* Construction precedes the first stamped shell measurement. Use real
   * native bounds while hidden; only StageRect may authorize display. */
  if (w <= 0) w = (int)NSWidth([shell bounds]);
  if (h <= 0) h = (int)NSHeight([shell bounds]);
  if (w <= 0 || h <= 0)
    return shim_creation_fail("shell_native_construction_bounds_unavailable");
  int handle = shim_table_alloc();
  if (!handle) return 0;
  shim_slot_get(handle)->context_kind = 1;
  shim_client_init();
  cef_dictionary_value_t* extra = shim_webmcp_extra_or_fail(WEBMCP_KIND_PAGE, handle);
  if (!extra) return 0;
  shim_mac_content_t* r = shim_mac_content_reserve(handle);
  if (!r) { shim_table_free(handle); return 0; }
  r->x = x; r->y = y; r->width = w; r->height = h;
  r->container = shim_mac_surface_create(r, shell);
  if (!r->container) {
    shim_table_free(handle);
    return shim_creation_fail("mac_content_container_creation_failed");
  }
  cef_window_info_t wi;
  cef_browser_settings_t settings;
  cef_string_t target;
  memset(&wi, 0, sizeof(wi));
  wi.size = sizeof(wi);
  memset(&settings, 0, sizeof(settings));
  wi.parent_view = (cef_window_handle_t)r->container;
  wi.bounds.width = w; wi.bounds.height = h;
  wi.hidden = 1;
  settings.size = sizeof(settings);
  shim_set_str(&target, url, len);
  shim_client_init();
  cef_client_t* client = shim_client();
  client->base.add_ref(&client->base);
  context->base.base.add_ref(&context->base.base);
  int previous_pending = g_pending_handle;
  g_pending_handle = handle;
  cef_browser_t* browser = p_cef_browser_host_create_browser_sync(
      &wi, client, &target, &settings, extra, context);
  g_pending_handle = previous_pending;
  if (!browser) {
    shim_table_free(handle);
    return shim_creation_fail("cef_native_browser_creation_failed");
  }
  shim_slot_t* slot = shim_slot_get(handle);
  r = shim_mac_content_get(handle);
  if (!slot || slot->retiring || !r) {
    browser->base.release(&browser->base);
    return shim_creation_fail("browser_retired_during_creation");
  }
  if (!slot->browser) {
    slot->browser = browser;
    slot->browser_id = browser->get_identifier(browser);
  } else {
    browser->base.release(&browser->base);
  }
  browser = slot->browser;
  r->browser_id = browser->get_identifier(browser);
  cef_browser_host_t* host = browser->get_host(browser);
  r->page = host ? host->get_window_handle(host) : NULL;
  if (host) host->base.release(&host->base);
  shim_mac_content_observe_lifetime(r);
  shim_mac_content_input_install();
  shim_mac_accessibility_apply(browser);
  r = shim_mac_content_get(handle);
  if (!r) return shim_creation_fail("browser_retired_during_accessibility_setup");
  shim_mac_content_refresh(r);
  shim_mac_request_stage_rect();
  r = shim_mac_content_get(handle);
  if (!r) return shim_creation_fail("browser_retired_during_presentation_setup");
  NSLog(@"[gormlin browser] content_created handle=%d browser_id=%d incarnation=%llu page=%p parent=%p",
        handle, r->browser_id, (unsigned long long)r->incarnation, r->page, r->container);
  return handle;
}
