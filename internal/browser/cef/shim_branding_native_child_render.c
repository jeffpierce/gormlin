//go:build windows || darwin || linux

/* The Windows bootstrap client is intentionally C-only. Keep the renderer
 * bridge here so it can be linked into that child without Go callbacks. */
#ifdef GORMLIN_CEF_NATIVE_CHILD

#include "shim_internal.h"
#include "shim_branding.h"
#include "shim_read_internal.h"
#include "shim_webmcp.h"
#include <stdio.h>
#include <string.h>

static void branding_outcome(cef_browser_t* browser, cef_frame_t* frame,
                             const char* cause) {
  cef_process_message_t* message =
      shim_read_message("gormlin.brand.frame.v1", 1);
  cef_frame_t* carrier = shim_branding_receipt_frame(browser, frame);
  cef_list_value_t* list = NULL;
  unsigned short wide[128];
  int i = 0, id = browser != NULL && browser->get_identifier != NULL
                         ? browser->get_identifier(browser) : -1;
  if (message != NULL && message->get_argument_list != NULL)
    list = message->get_argument_list(message);
  while (cause != NULL && cause[i] != 0 && i < 127) {
    wide[i] = (unsigned short)(unsigned char)cause[i];
    i++;
  }
  if (list != NULL && shim_read_set_text(list, 0, wide, i)) {
    list->base.release(&list->base);
    list = NULL;
    if (carrier != NULL && carrier->send_process_message != NULL) {
      carrier->send_process_message(carrier, PID_BROWSER, message);
      carrier->base.release(&carrier->base);
      return;
    }
  }
  if (list != NULL) list->base.release(&list->base);
  if (message != NULL) message->base.release(&message->base);
  if (carrier != NULL) carrier->base.release(&carrier->base);
  fprintf(stderr, "Gormlin UA branding renderer outcome=%s browser_id=%d cause=%s\n",
          cause == NULL ? "applied" : "failed", id,
          cause == NULL ? "receipt_transport_unavailable" : cause);
}

void shim_branding_render_created(cef_browser_t* browser, cef_frame_t* frame,
                                  cef_v8context_t* context) {
  char suffix[128] = {0}, code[4096];
  unsigned short wide[4096];
  cef_string_t script, source;
  cef_v8value_t* value = NULL;
  cef_v8exception_t* exception = NULL;
  int id = browser != NULL && browser->get_identifier != NULL
               ? browser->get_identifier(browser) : -1;
  int enabled = 0, ok = 0, kind = 0;
  const char* cause = NULL;
  if (browser != NULL) kind = shim_webmcp_browser_kind(browser);
  if (browser == NULL || frame == NULL || context == NULL)
    cause = "renderer_context_unavailable";
  else if (kind != 0 && kind != WEBMCP_KIND_PAGE) return;
  /* The WebMCP table forgets a page's kind when CEF destroys the old browser
   * object after its replacement exists. Branding's own page registry, which
   * only page browsers enter, still answers for that ID. */
  else if (kind == 0 && !shim_branding_page_allowed(browser)) return;
  else if (!shim_branding_page_config(browser, &enabled, suffix)) {
    if (!shim_branding_context_pending(browser, frame, context)) {
      shim_branding_policy_report(browser, frame,
                                 "renderer_policy_context_queue_full");
    }
    return;
  }
  else if (!enabled) return;
  else if (!shim_branding_build_script(suffix, code, sizeof(code)))
    cause = "branding_script_unavailable";
  if (cause != NULL) goto report;
  if (context->enter == NULL || !context->enter(context)) {
    cause = "renderer_context_enter_failed";
    goto report;
  }
  for (size_t i = 0; code[i] != 0; i++)
    wide[i] = (unsigned short)(unsigned char)code[i];
  shim_set_str(&script, wide, (int)strlen(code));
  shim_set_str(&source, SHIM_UTF16_LITERAL("gormlin://native/branding"), 25);
  ok = context->eval(context, &script, &source, 1, &value, &exception);
  if (!ok) cause = "renderer_branding_eval_failed";
  else if (value == NULL || value->is_bool == NULL || !value->is_bool(value) ||
           value->get_bool_value == NULL || !value->get_bool_value(value))
    cause = "native_user_agent_data_unavailable";
  if (exception != NULL) exception->base.release(&exception->base);
  if (value != NULL) value->base.release(&value->base);
  context->exit(context);
report:
  branding_outcome(browser, frame, cause);
}

#endif
