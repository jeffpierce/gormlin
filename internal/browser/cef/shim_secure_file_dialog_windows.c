//go:build windows

#include "shim_internal.h"
#include "include/capi/cef_dialog_handler_capi.h"

static void CEF_CALLBACK add_ref(cef_base_ref_counted_t* base) { (void)base; }
static int CEF_CALLBACK release(cef_base_ref_counted_t* base) { (void)base; return 0; }
static int CEF_CALLBACK has_one(cef_base_ref_counted_t* base) { (void)base; return 0; }
static int CEF_CALLBACK has_any(cef_base_ref_counted_t* base) { (void)base; return 1; }

/* Chromium delegates the system file chooser to a separate dialog runner.
 * The CEF UI thread's pre-show hook cannot gate that HWND. */
static int CEF_CALLBACK refuse_file_dialog(
    cef_dialog_handler_t* self, cef_browser_t* browser, cef_file_dialog_mode_t mode,
    const cef_string_t* title, const cef_string_t* default_file_path,
    cef_string_list_t accept_filters, cef_string_list_t accept_extensions,
    cef_string_list_t accept_descriptions, cef_file_dialog_callback_t* callback) {
  (void)self; (void)mode; (void)title; (void)default_file_path;
  (void)accept_filters; (void)accept_extensions; (void)accept_descriptions;
  shim_lifecycle_browser_t* entry = shim_lifecycle_find_browser(browser);
  shim_secure_surface_receipt("file_dialog", "native_capture_gate_unavailable", "creation_refused",
                              entry ? entry->profile : 0, browser ? browser->get_identifier(browser) : 0, 0);
  if (callback) {
    callback->cancel(callback);
    callback->base.release(&callback->base);
  }
  if (browser) browser->base.release(&browser->base);
  return 1;
}

cef_dialog_handler_t* CEF_CALLBACK shim_secure_file_dialog_handler(cef_client_t* client) {
  (void)client;
  static cef_dialog_handler_t handler = {
    .base = {sizeof(cef_dialog_handler_t), add_ref, release, has_one, has_any},
    .on_file_dialog = refuse_file_dialog,
  };
  return &handler;
}
