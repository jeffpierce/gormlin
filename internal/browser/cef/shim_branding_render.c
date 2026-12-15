//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_branding.h"
#include "shim_read_internal.h"

extern void goCefBrandOutcome(int browser_id, int capture_only,
                              const char* cause);

#ifndef GORMLIN_CEF_NATIVE_CHILD
static void send_outcome(cef_browser_t* browser, cef_frame_t* frame,
                         const char* cause) {
  cef_process_message_t* message = shim_read_message("gormlin.brand.frame.v1", 1);
  cef_frame_t* carrier = shim_branding_receipt_frame(browser, frame);
  cef_list_value_t* list;
  unsigned short text[128];
  int n = 0;
  if (message == NULL || message->get_argument_list == NULL ||
      carrier == NULL || carrier->send_process_message == NULL) goto failed;
  list = message->get_argument_list(message);
  if (list == NULL) goto failed;
  while (cause != NULL && cause[n] != 0 && n < 127) {
    text[n] = (unsigned short)(unsigned char)cause[n];
    n++;
  }
  if (!shim_read_set_text(list, 0, text, n)) {
    list->base.release(&list->base);
    goto failed;
  }
  list->base.release(&list->base);
  carrier->send_process_message(carrier, PID_BROWSER, message);
  carrier->base.release(&carrier->base);
  return;
failed:
  if (message != NULL) message->base.release(&message->base);
  if (carrier != NULL) carrier->base.release(&carrier->base);
  shim_branding_policy_report(browser, frame,
      cause != NULL ? cause : "renderer_receipt_unavailable");
}

void shim_branding_render_created(cef_browser_t* browser, cef_frame_t* frame,
                                  cef_v8context_t* context) {
  char suffix[128] = {0}, code[4096];
  unsigned short wide[4096];
  cef_string_t script, source;
  cef_v8value_t* value = NULL;
  cef_v8exception_t* exception = NULL;
  const char* cause = NULL;
  int enabled = 0;
  if (browser == NULL || frame == NULL || context == NULL) {
    if (browser != NULL)
      shim_branding_policy_report(browser, frame, "renderer_context_unavailable");
    return;
  }
  if (shim_frame_url_has_prefix(frame, "gormlin://shell/") ||
      (frame->is_main != NULL && frame->is_main(frame) &&
       shim_frame_url_has_prefix(frame, "about:blank"))) return;
  int kind = shim_webmcp_browser_kind(browser);
  if (kind != 0 && kind != WEBMCP_KIND_PAGE) return;
  if (!shim_branding_page_config(browser, &enabled, suffix)) {
    if (!shim_branding_context_pending(browser, frame, context))
      shim_branding_policy_report(browser, frame,
                                  "renderer_policy_context_queue_full");
    return;
  }
  if (!enabled) return;
  if (!shim_branding_build_script(suffix, code, sizeof(code))) {
    cause = "branding_script_unavailable";
    goto report;
  }
  if (context->enter == NULL || !context->enter(context)) {
    cause = "renderer_context_enter_failed";
    goto report;
  }
  for (size_t i = 0; code[i] != 0; i++) wide[i] = (unsigned short)(unsigned char)code[i];
  shim_set_str(&script, wide, (int)strlen(code));
  shim_set_str(&source, SHIM_UTF16_LITERAL("gormlin://native/branding"), 25);
  int ok = context->eval(context, &script, &source, 1, &value, &exception);
  if (!ok) cause = "renderer_branding_eval_failed";
  else if (value == NULL || value->is_bool == NULL || !value->is_bool(value) ||
           value->get_bool_value == NULL || !value->get_bool_value(value))
    cause = "native_user_agent_data_unavailable";
  if (exception != NULL) exception->base.release(&exception->base);
  if (value != NULL) value->base.release(&value->base);
  context->exit(context);
report:
  send_outcome(browser, frame, cause);
}
#endif

int shim_branding_browser_message(cef_browser_t* browser, cef_frame_t* frame,
                                  cef_process_id_t source,
                                  cef_process_message_t* message) {
  cef_list_value_t* list;
  unsigned short* value = NULL;
  int length = 0, i, bid;
  char cause[128];
  if (source != PID_RENDERER || browser == NULL || message == NULL ||
      message->get_argument_list == NULL) return 0;
  bid = browser->get_identifier != NULL ? browser->get_identifier(browser) : -1;
  if (shim_read_name_is(message, "gormlin.brand.policy.failure.v1")) {
    list = message->get_argument_list(message);
    if (list == NULL) return 0;
    if (shim_read_arg_text(list, 0, 128, &value, &length) != 0) {
      list->base.release(&list->base);
      return 0;
    }
    for (i = 0; i < length && i < (int)sizeof(cause) - 1; i++)
      cause[i] = (char)(value[i] & 0xff);
    cause[i] = 0;
    free(value);
    list->base.release(&list->base);
    goCefBrandOutcome(bid, 0, cause[0] != 0 ? cause : "renderer_policy_failure");
    (void)frame;
    return 1;
  }
  if (!shim_read_name_is(message, "gormlin.brand.frame.v1")) return 0;
  list = message->get_argument_list(message);
  if (list == NULL) return 0;
  if (shim_read_arg_text(list, 0, 128, &value, &length) != 0) {
    list->base.release(&list->base);
    return 0;
  }
  for (i = 0; i < length && i < (int)sizeof(cause) - 1; i++)
    cause[i] = (char)(value[i] & 0xff);
  cause[i] = 0;
  free(value);
  list->base.release(&list->base);
  goCefBrandOutcome(bid, 0, cause[0] != 0 ? cause : NULL);
  (void)frame;
  return 1;
}
