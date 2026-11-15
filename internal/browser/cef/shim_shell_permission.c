//go:build windows || darwin || linux

#include "shim_internal.h"
#include "include/capi/cef_permission_handler_capi.h"

/*
 * Shell clipboard permission, user-initiated only (project lead, 2026-10-22: web-page
 * clipboard "Allow, user-initiated only").
 *
 * The shell writes the clipboard from a host event after the operator picks a
 * right-click item. The page has no user activation by then, so Chromium asks
 * for clipboard permission. With the Alloy style an unhandled prompt is
 * CEF_PERMISSION_RESULT_IGNORE: the write promise never settles (witnessed:
 * TimeoutError after 4 s). A clipboard-only prompt from the shell is granted
 * once, within 3 s of a clipboard menu choice in that shell browser. Any other
 * shell clipboard prompt is denied, so it fails fast instead of hanging. Other
 * shell prompts keep CEF's default handling. Page browsers (tabs and their
 * popups) are handed to shim_page_permission.c, which defers to Go.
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
  int popup = handle == 0 && browser != NULL && browser->get_identifier != NULL &&
              shim_popup_tracked(browser->get_identifier(browser));
  (void)self;
  /* Web pages (tabs and their popups) are answered by Go, from the stored
   * per-origin decision or the project lead's prompt; the callback is kept until then. */
  if ((shim_kind_is_page(context_kind) || popup) && callback != NULL && browser != NULL) {
    int owner = popup ? shim_popup_opener_handle(browser->get_identifier(browser)) : handle;
    int queued = shim_page_permission_request(browser, owner, popup, 0, prompt_id,
            requesting_origin, requested_permissions, callback);
    if (queued > 0) {
      browser->base.release(&browser->base);
      return 1;
    }
    /* IGNORE refuses the page without Chromium storing a decision; CEF runs a
     * result given inside this callback later, after any reset made here. */
    pp_target_t target;
    shim_pp_target_fill(&target, browser, owner, 0, requested_permissions, requesting_origin);
    callback->cont(callback, CEF_PERMISSION_RESULT_IGNORE);
    goCefPermissionPrompt(handle, context_kind, (unsigned int)requested_permissions, 2, queued == 0 ? 4 : queued == -1 ? 5 : 6);
    shim_pp_settle(&target, 0, queued == 0 ? PP_CAUSE_TABLE_FULL : queued == -1 ? PP_CAUSE_TARGET_UNAVAILABLE : PP_CAUSE_HOST_CLOSING, PP_MODE_LEAVE);
    shim_pp_target_release(&target);
    callback->base.release(&callback->base);
    browser->base.release(&browser->base);
    return 1;
  }
  if (context_kind == SHIM_CONTEXT_SHELL && requested_permissions == CEF_PERMISSION_TYPE_CLIPBOARD &&
      callback != NULL && callback->cont != NULL) {
    int armed = g_armed_handle == handle && GetTickCount64() <= g_armed_until;
    g_armed_handle = 0;
    g_armed_until = 0;
    callback->cont(callback, armed ? CEF_PERMISSION_RESULT_ACCEPT
                                   : CEF_PERMISSION_RESULT_DENY);
    handled = 1;
    decision = armed ? 1 : 2;
    cause = armed ? 1 : 2;
  } else if (context_kind == SHIM_CONTEXT_SHELL) {
    cause = 3;
  }
  goCefPermissionPrompt(handle, context_kind, (unsigned int)requested_permissions,
                        decision, cause);
  if (callback != NULL) callback->base.release(&callback->base);
  if (browser != NULL) browser->base.release(&browser->base);
  return handled;
}

/* getUserMedia and screen capture arrive here, not at the prompt callback.
 * Tabs and popups are answered by Go; the shell keeps CEF's default (deny). */
static int CEF_CALLBACK request_media_access(
    cef_permission_handler_t* self, cef_browser_t* browser, cef_frame_t* frame,
    const cef_string_t* requesting_origin, uint32_t requested_permissions,
    cef_media_access_callback_t* callback) {
  int handle = prompt_handle(browser);
  shim_slot_t* slot = handle > 0 ? shim_slot_get(handle) : NULL;
  int context_kind = slot != NULL ? slot->context_kind : 0;
  int popup = handle == 0 && browser != NULL &&
              shim_popup_tracked(browser->get_identifier(browser));
  int handled = 0;
  (void)self;
  if ((shim_kind_is_page(context_kind) || popup) && callback != NULL && browser != NULL) {
    int owner = popup ? shim_popup_opener_handle(browser->get_identifier(browser)) : handle;
    handled = 1;
    int queued = shim_page_permission_request(browser, owner, popup, 1, 0,
            requesting_origin, requested_permissions, callback);
    if (queued <= 0) {
      pp_target_t target;
      shim_pp_target_fill(&target, browser, owner, 1, requested_permissions, requesting_origin);
      callback->cancel(callback);
      goCefPermissionPrompt(handle, context_kind, (unsigned int)requested_permissions, 2, queued == 0 ? 4 : queued == -1 ? 5 : 6);
      callback->base.release(&callback->base);
      shim_pp_settle(&target, 0, queued == 0 ? PP_CAUSE_TABLE_FULL : queued == -1 ? PP_CAUSE_TARGET_UNAVAILABLE : PP_CAUSE_HOST_CLOSING, PP_MODE_LEAVE);
      shim_pp_target_release(&target);
    }
  } else if (callback != NULL) {
    callback->base.release(&callback->base);
  }
  if (frame != NULL) frame->base.release(&frame->base);
  if (browser != NULL) browser->base.release(&browser->base);
  return handled;
}

static void CEF_CALLBACK dismiss_permission_prompt(
    cef_permission_handler_t* self, cef_browser_t* browser, uint64_t prompt_id,
    cef_permission_request_result_t result) {
  (void)self;
  shim_page_permission_withdraw_prompt(browser, prompt_id, (int)result);
  if (browser != NULL) browser->base.release(&browser->base);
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
    g_permission_handler->on_request_media_access_permission = request_media_access;
    g_permission_handler->on_dismiss_permission_prompt = dismiss_permission_prompt;
  }
  client->get_permission_handler = get_permission_handler;
}
