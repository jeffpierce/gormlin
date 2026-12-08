//go:build darwin

#import <Foundation/Foundation.h>
#include "include/cef_command_ids.h"
#include "shim_presentation_mac.h"
#include "shim_download.h"

/* Chrome-style page windows run Chrome's own accelerators (Cmd-T, Cmd-L,
 * Cmd-W, ...) against the page window's hidden Browser. When one of them
 * reaches Chrome's command layer instead of on_pre_key_event, it would act on
 * a Browser the operator cannot see. This handler turns each such command into
 * the same keyboard event on_pre_key_event emits, so the one Go shortcut table
 * (cmd/gormlin/browserkeyboard.go) decides what it means, and returns handled.
 * CEF command ids are pinned by the CEF API hash check at startup. */
enum { MOD_SHIFT = 1 << 1, MOD_OPTION = 1 << 3, MOD_COMMAND = 1 << 7 };

static cef_command_handler_t* g_command = NULL;

static int chrome_command_key(int command, int* mods) {
  *mods = MOD_COMMAND;
  switch (command) {
    case IDC_NEW_TAB: return 0x54;
    case IDC_RESTORE_TAB: *mods |= MOD_SHIFT; return 0x54;
    case IDC_CLOSE_TAB: return 0x57;
    case IDC_FOCUS_LOCATION: return 0x4c;
    case IDC_RELOAD: return 0x52;
    case IDC_RELOAD_BYPASSING_CACHE: *mods |= MOD_SHIFT; return 0x52;
    case IDC_FIND: return 0x46;
    case IDC_BOOKMARK_THIS_TAB: return 0x44;
    case IDC_ZOOM_PLUS: return 0xbb;
    case IDC_ZOOM_MINUS: return 0xbd;
    case IDC_ZOOM_NORMAL: return 0x30;
    case IDC_SELECT_NEXT_TAB: return 0x22;
    case IDC_SELECT_PREVIOUS_TAB: return 0x21;
    /* View page source opens in a Gormlin tab, not Chrome's hidden window. */
    case IDC_VIEW_SOURCE: *mods |= MOD_OPTION; return 0x55;
    default: return 0;
  }
}

static int CEF_CALLBACK on_chrome_command(cef_command_handler_t* self,
    cef_browser_t* browser, int command_id,
    cef_window_open_disposition_t disposition) {
  (void)self; (void)disposition;
  if(shim_lifecycle_command_fenced(browser,command_id))return 1;
  if (shim_download_gate_save_page(browser, command_id)) {
    if (browser != NULL) browser->base.release(&browser->base);
    return 1;
  }
  int mods = 0;
  int key = chrome_command_key(command_id, &mods);
  if (browser == NULL || key == 0) return 0;
  int handle = shim_table_find_by_browser_id(browser->get_identifier(browser));
  if (handle <= 0 || !shim_mac_content_is_handle(handle)) return 0;
  NSLog(@"[gormlin cef mac command] chrome_command command_id=%d handle=%d key=0x%x modifiers=0x%x routed=shortcut_table",
        command_id, handle, key, mods);
  shim_emit_chrome_command_key(handle, key | (mods << 16));
  return 1;
}

static cef_command_handler_t* CEF_CALLBACK get_command_handler(cef_client_t* client) {
  (void)client;
  if (g_command == NULL) return NULL;
  g_command->base.add_ref(&g_command->base);
  return g_command;
}

void shim_mac_command_install(cef_client_t* client) {
  if (g_command == NULL) {
    g_command = shim_rc_new(sizeof(*g_command));
    if (g_command == NULL) return;
    g_command->on_chrome_command = on_chrome_command;
  }
  client->get_command_handler = get_command_handler;
}
