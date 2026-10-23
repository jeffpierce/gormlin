//go:build windows || darwin || linux

#include "shim_internal.h"
#include "include/capi/cef_permission_handler_capi.h"

/*
 * Shell clipboard permission, user-initiated only (Jeff, 2026-10-22: web-page
 * clipboard "Allow, user-initiated only").
 *
 * The shell writes the clipboard from a host event after the operator picks a
 * right-click item. The page has no user activation by then, so Chromium asks
 * for clipboard permission. With the Alloy style an unhandled prompt is
 * CEF_PERMISSION_RESULT_IGNORE: the write promise never settles (witnessed:
 * TimeoutError after 4 s). A clipboard-only prompt from the shell is granted
 * once, within 3 s of a clipboard menu choice in that shell browser. Any other
 * shell clipboard prompt is denied, so it fails fast instead of hanging. Other
 * prompts, and every prompt from page browsers, keep CEF's default handling.
 */

extern void goCefPermissionPrompt(int handle, int context_kind,
    unsigned int permissions, int decision, int cause);

#define SHELL_CLIPBOARD_ARM_MS 3000ULL

static cef_permission_handler_t* g_permission_handler = NULL;
static int g_armed_handle = 0;
static unsigned long long g_armed_until = 0;

void shim_shell_clipboard_arm(int handle) {
  g_armed_handle = handle;
  g_armed_until = GetTickCount64() + SHELL_CLIPBOARD_ARM_MS;
}

static int prompt_handle(cef_browser_t* browser) {
  if (browser == NULL || browser->get_identifier == NULL) return 0;
  return shim_table_find_by_browser_id(browser->get_identifier(browser));
}

/* decision: 0 default handling, 1 accepted, 2 denied.
 * cause: 0 not a shell prompt, 1 operator menu choice, 2 not operator
 * initiated (no armed menu choice), 3 not a clipboard-only prompt. */
static int CEF_CALLBACK show_permission_prompt(
    cef_permission_handler_t* self, cef_browser_t* browser,
    uint64_t prompt_id, const cef_string_t* requesting_origin,
    uint32_t requested_permissions, cef_permission_prompt_callback_t* callback) {
  int handle = prompt_handle(browser);
  shim_slot_t* slot = handle > 0 ? shim_slot_get(handle) : NULL;
  int context_kind = slot != NULL ? slot->context_kind : 0;
  int handled = 0, decision = 0, cause = 0;
  (void)self; (void)prompt_id; (void)requesting_origin;
  if (context_kind == 2 && requested_permissions == CEF_PERMISSION_TYPE_CLIPBOARD &&
      callback != NULL && callback->cont != NULL) {
    int armed = g_armed_handle == handle && GetTickCount64() <= g_armed_until;
    g_armed_handle = 0;
    g_armed_until = 0;
    callback->cont(callback, armed ? CEF_PERMISSION_RESULT_ACCEPT
                                   : CEF_PERMISSION_RESULT_DENY);
    handled = 1;
    decision = armed ? 1 : 2;
    cause = armed ? 1 : 2;
  } else if (context_kind == 2) {
    cause = 3;
  }
  goCefPermissionPrompt(handle, context_kind, (unsigned int)requested_permissions,
                        decision, cause);
  if (callback != NULL) callback->base.release(&callback->base);
  if (browser != NULL) browser->base.release(&browser->base);
  return handled;
}

static cef_permission_handler_t* CEF_CALLBACK get_permission_handler(
    cef_client_t* self) {
  (void)self;
  if (g_permission_handler != NULL)
    g_permission_handler->base.add_ref(&g_permission_handler->base);
  return g_permission_handler;
}

void shim_shell_permission_install(cef_client_t* client) {
  if (client == NULL) return;
  if (g_permission_handler == NULL) {
    g_permission_handler = (cef_permission_handler_t*)shim_rc_new(
        sizeof(*g_permission_handler));
    if (g_permission_handler == NULL) return;
    g_permission_handler->on_show_permission_prompt = show_permission_prompt;
  }
  client->get_permission_handler = get_permission_handler;
}
