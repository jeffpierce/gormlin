//go:build windows || linux

#include "shim_internal.h"
#include "shim_secure_capture.h"

/* The void DevTools admission can still create a browser after the normal
 * lifecycle allocation fails. Keep this fallback client allocation-free and
 * dedicated to those already-quarantined creations. */
static void CEF_CALLBACK static_add_ref(cef_base_ref_counted_t* base) { (void)base; }
static int CEF_CALLBACK static_release(cef_base_ref_counted_t* base) { (void)base; return 0; }
static int CEF_CALLBACK static_has_one(cef_base_ref_counted_t* base) { (void)base; return 0; }
static int CEF_CALLBACK static_has_any(cef_base_ref_counted_t* base) { (void)base; return 1; }

#define STATIC_CEF_BASE(type) {sizeof(type), static_add_ref, static_release, static_has_one, static_has_any}

static void CEF_CALLBACK close_quarantined(cef_life_span_handler_t* self, cef_browser_t* browser) {
  (void)self;
  int id = browser->get_identifier(browser);
  cef_browser_host_t* host = browser->get_host(browser);
  shim_secure_surface_receipt("devtools_window", "lifecycle_reservation_failed",
                              host ? "close_requested" : "close_failed", 0, id, 0);
  if (host) {
    uintptr_t native = (uintptr_t)host->get_window_handle(host);
#if defined(_WIN32)
    HWND root = native ? GetAncestor((HWND)native, GA_ROOT) : NULL;
    if (root && root != (HWND)(uintptr_t)shim_views_window_handle())
      shim_secure_transient_withhold(root, 0);
#endif
    if (native && !shim_window_native_hide(native))
      shim_secure_surface_receipt("devtools_window", "lifecycle_reservation_failed",
                                  "hide_unconfirmed", 0, id, 0);
    host->close_browser(host, 1);
    host->base.release(&host->base);
  }
  browser->base.release(&browser->base);
}

static void CEF_CALLBACK quarantined_closed(cef_life_span_handler_t* self, cef_browser_t* browser) {
  (void)self;
  shim_secure_surface_receipt("devtools_window", "lifecycle_reservation_failed",
                              "browser_closed", 0, browser->get_identifier(browser), 0);
  browser->base.release(&browser->base);
  shim_lifecycle_native_reservation_settled();
}

static cef_life_span_handler_t* CEF_CALLBACK quarantine_lifespan(cef_client_t* client) {
  (void)client;
  static cef_life_span_handler_t lifespan = {
    .base = STATIC_CEF_BASE(cef_life_span_handler_t),
    .on_after_created = close_quarantined,
    .on_before_close = quarantined_closed,
  };
  return &lifespan;
}

cef_client_t* shim_devtools_quarantine_client(void) {
  static cef_client_t client = {
    .base = STATIC_CEF_BASE(cef_client_t),
    .get_life_span_handler = quarantine_lifespan,
#if defined(_WIN32)
    .get_dialog_handler = shim_secure_file_dialog_handler,
#endif
  };
  return &client;
}
