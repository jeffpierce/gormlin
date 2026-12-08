//go:build windows || linux

#include "shim_internal.h"
#include "shim_download.h"
#include "include/capi/cef_command_handler_capi.h"
#include "include/cef_command_ids.h"
#if defined(_WIN32)
#include "shim_secure_capture.h"
#endif

/* Chrome's own page-zoom commands on Windows and Linux. Ctrl+mouse wheel over
 * a page reaches Chrome as IDC_ZOOM_PLUS/IDC_ZOOM_MINUS (via
 * Browser::ContentsZoomChange) and would zoom without Gormlin, leaving the
 * address-bar badge stale. Each becomes the Ctrl+= / Ctrl+- / Ctrl+0 event
 * on_pre_key_event emits, tagged source=chrome_command, so the Go shortcut
 * table applies it and the badge shows it. Chrome's View page source
 * (IDC_VIEW_SOURCE) becomes Ctrl+U the same way, so the source opens in a
 * Gormlin tab and never in the page's hidden Chrome window. Every other command
 * keeps Chrome's default. macOS routes these in shim_mac_command_darwin.m. */

static cef_command_handler_t* g_zoom_command = NULL;

static int zoom_command_key(int command_id) {
  switch (command_id) {
    case IDC_ZOOM_PLUS: return 0xbb;
    case IDC_ZOOM_MINUS: return 0xbd;
    case IDC_ZOOM_NORMAL: return 0x30;
    case IDC_VIEW_SOURCE: return 0x55;
    default: return 0;
  }
}

static int zoom_command(cef_browser_t* browser, int command_id) {
  if(shim_lifecycle_command_fenced(browser,command_id))return 1;
  if (shim_download_gate_save_page(browser, command_id)) return 1;
#if defined(_WIN32)
  /* A secure page's DevTools is not opened: its window would be shown before
   * its capture exclusion could be read back (shim_secure_capture.h). */
  if (shim_secure_capture_devtools_refused(browser, command_id)) return 1;
#endif
  int key = zoom_command_key(command_id);
  if (browser == NULL || key == 0) return 0;
  int handle = shim_table_find_by_browser_id(browser->get_identifier(browser));
  shim_slot_t* slot = handle > 0 ? shim_slot_get(handle) : NULL;
  if (slot == NULL || slot->retiring || !shim_kind_is_page(slot->context_kind)) return 0;
  shim_emit_chrome_command_key(handle, key | (EVENTFLAG_CONTROL_DOWN << 16));
  return 1;
}

/* CEF hands the command callbacks their own browser reference
 * (command_handler cpptoc); each releases it once (gormlin_bugs:591). */
static int CEF_CALLBACK on_zoom_command(cef_command_handler_t* self,
    cef_browser_t* browser, int command_id,
    cef_window_open_disposition_t disposition) {
  (void)self; (void)disposition;
  int handled = zoom_command(browser, command_id);
  if (browser != NULL) browser->base.release(&browser->base);
  return handled;
}

/* A zoom-only handler keeps Chrome's answer (true) for every menu item, page
 * action and toolbar button rather than leaving the members NULL. */
static int CEF_CALLBACK keep_menu_item(cef_command_handler_t* self,
    cef_browser_t* browser, int command_id) {
  (void)self; (void)command_id;
  if (browser != NULL) browser->base.release(&browser->base);
  return 1;
}

static int CEF_CALLBACK keep_page_action(cef_command_handler_t* self,
    cef_chrome_page_action_icon_type_t icon_type) {
  (void)self; (void)icon_type;
  return 1;
}

static int CEF_CALLBACK keep_toolbar_button(cef_command_handler_t* self,
    cef_chrome_toolbar_button_type_t button_type) {
  (void)self; (void)button_type;
  return 1;
}

static cef_command_handler_t* CEF_CALLBACK get_zoom_command_handler(cef_client_t* client) {
  (void)client;
  if (g_zoom_command == NULL) return NULL;
  g_zoom_command->base.add_ref(&g_zoom_command->base);
  return g_zoom_command;
}

void shim_zoom_command_install(cef_client_t* client) {
  if (g_zoom_command == NULL) {
    g_zoom_command = shim_rc_new(sizeof(*g_zoom_command));
    if (g_zoom_command == NULL) return;
    g_zoom_command->on_chrome_command = on_zoom_command;
    g_zoom_command->is_chrome_app_menu_item_visible = keep_menu_item;
    g_zoom_command->is_chrome_app_menu_item_enabled = keep_menu_item;
    g_zoom_command->is_chrome_page_action_icon_visible = keep_page_action;
    g_zoom_command->is_chrome_toolbar_button_visible = keep_toolbar_button;
  }
  client->get_command_handler = get_zoom_command_handler;
}
