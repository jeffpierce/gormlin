//go:build windows || darwin || linux

/* Browser -> renderer: gormlin.webmcp.out.v1 [renderer, context, call_id, body].
 * Delivers the body to the polyfill of exactly that context, or answers
 * gormlin.webmcp.undeliverable.v1 with the reason, so a stale target fails in
 * milliseconds instead of at the call's deadline. */

#include "shim_internal.h"
#include "shim_read_render_private.h"
#include "shim_webmcp_render_private.h"

static void wm_undeliverable(cef_frame_t* frame, const unsigned short* renderer,
                             int renderer_len, const unsigned short* context,
                             int context_len, const unsigned short* call_id,
                             int call_len, int cause) {
  cef_process_message_t* message = shim_read_message("gormlin.webmcp.undeliverable.v1", 4);
  cef_list_value_t* list;
  if (message == NULL) return;
  list = message->get_argument_list(message);
  if (list == NULL) {
    message->base.release(&message->base);
    return;
  }
  shim_read_set_text(list, 0, renderer, renderer_len);
  shim_read_set_text(list, 1, context, context_len);
  shim_read_set_text(list, 2, call_id, call_len);
  shim_read_set_text(list, 3,
      cause == WEBMCP_UNDELIVERABLE_STALE ? SHIM_UTF16_LITERAL("stale_context")
                                          : SHIM_UTF16_LITERAL("not_installed"),
      cause == WEBMCP_UNDELIVERABLE_STALE ? 13 : 13);
  list->base.release(&list->base);
  frame->send_process_message(frame, PID_BROWSER, message);
}

/* 1: the polyfill accepted the body. */
static int wm_call_deliver(wm_context_t* entry, const unsigned short* body, int body_len) {
  cef_v8value_t *data, *result;
  cef_v8value_t* args[1];
  cef_string_t text;
  shim_set_str(&text, body, body_len);
  data = p_cef_v8value_create_string(&text);
  if (data == NULL) return 0;
  args[0] = data;
  data->base.add_ref(&data->base);           /* the argument is consumed */
  entry->context->base.add_ref(&entry->context->base); /* so is the context */
  result = entry->deliver->execute_function_with_context(entry->deliver, entry->context,
                                                         NULL, 1, args);
  data->base.release(&data->base);
  if (result == NULL) return 0;
  result->base.release(&result->base);
  return 1;
}

static int wm_out_impl(cef_browser_t* browser, cef_frame_t* frame,
                       cef_process_message_t* message) {
  cef_list_value_t* list = message->get_argument_list(message);
  unsigned short *renderer = NULL, *context = NULL, *call_id = NULL, *body = NULL;
  int renderer_len = 0, context_len = 0, call_len = 0, body_len = 0, i, bid;
  wm_context_t* entry = NULL;
  cef_v8context_t* actual = NULL;
  read_context_slot_t* slot = NULL;
  unsigned short frame_id[READ_FRAME_CAP];
  int frame_len = 0, cause = 0;
  if (list == NULL) return 1;
  if (list->get_size(list) != 4 ||
      shim_read_arg_text(list, 0, WEBMCP_TOKEN_CAP, &renderer, &renderer_len) != 0 ||
      shim_read_arg_text(list, 1, WEBMCP_TOKEN_CAP, &context, &context_len) != 0 ||
      shim_read_arg_text(list, 2, WEBMCP_CALL_CAP, &call_id, &call_len) != 0 ||
      shim_read_arg_text(list, 3, WEBMCP_CAP_HOST_BODY, &body, &body_len) != 0) {
    /* The browser process validated these before sending; a malformed one has
     * no identity to answer to. */
    goto done;
  }
  render_renderer_id();
  bid = render_browser_id(browser);
  if (renderer_len != g_renderer_len ||
      memcmp(renderer, g_renderer_id, (size_t)renderer_len * sizeof(unsigned short)) != 0) {
    cause = WEBMCP_UNDELIVERABLE_STALE;
    goto reply;
  }
  for (i = 0; i < WEBMCP_CONTEXT_SLOTS; i++) {
    wm_context_t* e = &g_wm_contexts[i];
    if (e->used && e->browser_id == bid && e->context_len == context_len &&
        memcmp(e->context_id, context, (size_t)context_len * sizeof(unsigned short)) == 0) {
      entry = e;
      break;
    }
  }
  if (entry == NULL) {
    /* No polyfill record: the context is either live without the polyfill
     * (never installed) or gone. The read slot says which. */
    if (render_get_actual(browser, frame, &actual, &slot, frame_id, &frame_len) &&
        slot != NULL && slot->context_len == context_len &&
        memcmp(slot->context_id, context, (size_t)context_len * sizeof(unsigned short)) == 0)
      cause = WEBMCP_UNDELIVERABLE_NOT_INSTALLED;
    else
      cause = WEBMCP_UNDELIVERABLE_STALE;
    goto reply;
  }
  if (entry->deliver == NULL) {
    cause = WEBMCP_UNDELIVERABLE_NOT_INSTALLED;
    goto reply;
  }
  if (!wm_call_deliver(entry, body, body_len)) {
    shim_webmcp_notify(frame, entry->context_id, entry->context_len,
                       WEBMCP_NATIVE_FAILED, "deliver_threw", NULL, 0);
    cause = WEBMCP_UNDELIVERABLE_NOT_INSTALLED;
    goto reply;
  }
  goto done;
reply:
  wm_undeliverable(frame, renderer, renderer_len, context, context_len, call_id,
                   call_len, cause);
done:
  if (actual != NULL) actual->base.release(&actual->base);
  list->base.release(&list->base);
  free(renderer); free(context); free(call_id); free(body);
  return 1;
}

int shim_webmcp_render_message(cef_browser_t* browser, cef_frame_t* frame,
                               cef_process_id_t source, cef_process_message_t* message) {
  if (!shim_read_name_is(message, "gormlin.webmcp.out.v1")) return 0;
  if (source != PID_BROWSER || browser == NULL || frame == NULL ||
      frame->is_main == NULL || !frame->is_main(frame) ||
      message->get_argument_list == NULL) return 1;
  return wm_out_impl(browser, frame, message);
}
