//go:build windows || darwin || linux

/* WebMCP in the browser process. Inbound: the renderer's posts, receipts and
 * undeliverable answers, admitted only from a renderer, for a page browser's
 * main frame, with a known type and a body within its cap; the native frame id
 * and URL are attached here and the rest goes to Go. Outbound: shim_webmcp_post
 * sends one host body to a named context. */

#include "shim_internal.h"
#include "shim_read_render_private.h"
#include "shim_slot_state.h"
#include "shim_webmcp_go.h"

extern void goCefWebMCPInbound(int handle, int browser_id, const unsigned short* frame,
    int frame_len, const unsigned short* renderer, int renderer_len,
    const unsigned short* context, int context_len, const unsigned short* url,
    int url_len, const unsigned short* type, int type_len,
    const unsigned short* body, int body_len);
extern void goCefWebMCPUndeliverable(int handle, int browser_id,
    const unsigned short* frame, int frame_len, const unsigned short* renderer,
    int renderer_len, const unsigned short* context, int context_len,
    const unsigned short* call_id, int call_len, int cause);
extern void goCefWebMCPNative(int handle, int browser_id, const unsigned short* renderer,
    int renderer_len, const unsigned short* context, int context_len, int event,
    const unsigned short* cause, int cause_len, const unsigned short* detail,
    int detail_len);
extern void goCefWebMCPDropped(int browser_id, int cause, const unsigned short* type,
    int type_len);

static void wmb_free_user(cef_string_userfree_t value) {
  if (value != NULL && p_cef_string_userfree_utf16_free != NULL)
    p_cef_string_userfree_utf16_free((void*)value);
}

/* Copies a native string into out (cap units); returns its length, or -1 when
 * absent or longer than cap. */
static int wmb_copy(cef_string_userfree_t value, unsigned short* out, int cap) {
  int n;
  if (value == NULL) return -1;
  n = (int)value->length;
  if (n > cap) { wmb_free_user(value); return -1; }
  if (n > 0) memcpy(out, value->str, (size_t)n * sizeof(unsigned short));
  wmb_free_user(value);
  return n;
}

typedef struct {
  int handle;
  int browser_id;
  unsigned short frame[READ_FRAME_CAP];
  int frame_len;
  unsigned short* renderer;
  int renderer_len;
  unsigned short* context;
  int context_len;
} wmb_origin_t;

/* Native identity of a message: it must come from a page browser's main frame. */
static int wmb_origin(cef_browser_t* browser, cef_frame_t* frame, cef_list_value_t* list,
                      size_t renderer_index, wmb_origin_t* out) {
  shim_slot_t* slot;
  memset(out, 0, sizeof(*out));
  out->browser_id = browser->get_identifier != NULL ? browser->get_identifier(browser) : -1;
  out->handle = out->browser_id > 0 ? shim_table_find_by_browser_id(out->browser_id) : 0;
  slot = out->handle > 0 ? shim_slot_get(out->handle) : NULL;
  if (slot == NULL || !shim_kind_is_host_readable(slot->context_kind)) return WEBMCP_DROP_NOT_PAGE_BROWSER;
  if (frame == NULL || frame->is_main == NULL || !frame->is_main(frame))
    return WEBMCP_DROP_NOT_MAIN_FRAME;
  out->frame_len = frame->get_identifier != NULL
      ? wmb_copy(frame->get_identifier(frame), out->frame, READ_FRAME_CAP) : -1;
  if (out->frame_len <= 0) return WEBMCP_DROP_NO_FRAME_IDENTITY;
  if (shim_read_arg_text(list, renderer_index, WEBMCP_TOKEN_CAP, &out->renderer,
                         &out->renderer_len) != 0 || out->renderer_len <= 0 ||
      shim_read_arg_text(list, renderer_index + 1, WEBMCP_TOKEN_CAP, &out->context,
                         &out->context_len) != 0 || out->context_len <= 0)
    return WEBMCP_DROP_MALFORMED;
  return 0;
}

static void wmb_origin_free(wmb_origin_t* o) {
  free(o->renderer);
  free(o->context);
}

static void wmb_inbound(cef_browser_t* browser, cef_frame_t* frame, cef_list_value_t* list) {
  wmb_origin_t o;
  unsigned short *type = NULL, *body = NULL, *url = NULL;
  int type_len = 0, body_len = 0, url_len, cap, drop;
  cef_string_userfree_t native_url;
  unsigned short* url_buf;
  if (list->get_size(list) != 4) { goCefWebMCPDropped(-1, WEBMCP_DROP_MALFORMED, NULL, 0); return; }
  drop = wmb_origin(browser, frame, list, 0, &o);
  if (drop != 0) { goCefWebMCPDropped(o.browser_id, drop, NULL, 0); goto done; }
  if (shim_read_arg_text(list, 2, 32, &type, &type_len) != 0) {
    goCefWebMCPDropped(o.browser_id, WEBMCP_DROP_MALFORMED, NULL, 0);
    goto done;
  }
  cap = shim_webmcp_type_cap(type, type_len);
  if (cap < 0) { goCefWebMCPDropped(o.browser_id, WEBMCP_DROP_BAD_TYPE, type, type_len); goto done; }
  if (shim_read_arg_text(list, 3, cap, &body, &body_len) != 0) {
    goCefWebMCPDropped(o.browser_id, WEBMCP_DROP_OVERSIZE, type, type_len);
    goto done;
  }
  native_url = frame->get_url != NULL ? frame->get_url(frame) : NULL;
  url_buf = (unsigned short*)malloc((WEBMCP_CAP_URL + 1) * sizeof(unsigned short));
  url_len = url_buf != NULL ? wmb_copy(native_url, url_buf, WEBMCP_CAP_URL) : -1;
  if (url_buf == NULL) wmb_free_user(native_url);
  if (url_len < 0) {
    free(url_buf);
    goCefWebMCPDropped(o.browser_id, WEBMCP_DROP_URL_TOO_LONG, type, type_len);
    goto done;
  }
  url = url_buf;
  goCefWebMCPInbound(o.handle, o.browser_id, o.frame, o.frame_len, o.renderer,
                     o.renderer_len, o.context, o.context_len, url, url_len, type,
                     type_len, body, body_len);
done:
  wmb_origin_free(&o);
  free(type); free(body); free(url);
}

static void wmb_undeliverable(cef_browser_t* browser, cef_frame_t* frame, cef_list_value_t* list) {
  wmb_origin_t o;
  unsigned short *call_id = NULL, *cause = NULL;
  int call_len = 0, cause_len = 0, code = 0, drop;
  if (list->get_size(list) != 4) { goCefWebMCPDropped(-1, WEBMCP_DROP_MALFORMED, NULL, 0); return; }
  drop = wmb_origin(browser, frame, list, 0, &o);
  if (drop != 0) { goCefWebMCPDropped(o.browser_id, drop, NULL, 0); goto done; }
  if (shim_read_arg_text(list, 2, WEBMCP_CALL_CAP, &call_id, &call_len) != 0 || call_len <= 0 ||
      shim_read_arg_text(list, 3, 32, &cause, &cause_len) != 0) {
    goCefWebMCPDropped(o.browser_id, WEBMCP_DROP_MALFORMED, NULL, 0);
    goto done;
  }
  if (shim_webmcp_ascii_equals(cause, cause_len, "stale_context")) code = WEBMCP_UNDELIVERABLE_STALE;
  else if (shim_webmcp_ascii_equals(cause, cause_len, "not_installed")) code = WEBMCP_UNDELIVERABLE_NOT_INSTALLED;
  else { goCefWebMCPDropped(o.browser_id, WEBMCP_DROP_MALFORMED, NULL, 0); goto done; }
  goCefWebMCPUndeliverable(o.handle, o.browser_id, o.frame, o.frame_len, o.renderer,
                           o.renderer_len, o.context, o.context_len, call_id, call_len, code);
done:
  wmb_origin_free(&o);
  free(call_id); free(cause);
}

static void wmb_native(cef_browser_t* browser, cef_frame_t* frame, cef_list_value_t* list) {
  wmb_origin_t o;
  unsigned short *cause = NULL, *detail = NULL;
  int cause_len = 0, detail_len = 0, event = 0, drop;
  if (list->get_size(list) != 5) { goCefWebMCPDropped(-1, WEBMCP_DROP_MALFORMED, NULL, 0); return; }
  drop = wmb_origin(browser, frame, list, 0, &o);
  if (drop != 0) { goCefWebMCPDropped(o.browser_id, drop, NULL, 0); goto done; }
  if (!shim_read_arg_int(list, 2, &event) || event < WEBMCP_NATIVE_INSTALLED ||
      event > WEBMCP_NATIVE_REFUSED ||
      shim_read_arg_text(list, 3, 64, &cause, &cause_len) != 0 ||
      shim_read_arg_text(list, 4, 128, &detail, &detail_len) != 0) {
    goCefWebMCPDropped(o.browser_id, WEBMCP_DROP_MALFORMED, NULL, 0);
    goto done;
  }
  goCefWebMCPNative(o.handle, o.browser_id, o.renderer, o.renderer_len, o.context,
                    o.context_len, event, cause, cause_len, detail, detail_len);
done:
  wmb_origin_free(&o);
  free(cause); free(detail);
}

int shim_webmcp_browser_message(cef_browser_t* browser, cef_frame_t* frame,
                                cef_process_id_t source, cef_process_message_t* message) {
  cef_list_value_t* list;
  int which;
  if (browser == NULL || message == NULL || message->get_argument_list == NULL) return 0;
  if (shim_read_name_is(message, "gormlin.webmcp.in.v1")) which = 1;
  else if (shim_read_name_is(message, "gormlin.webmcp.undeliverable.v1")) which = 2;
  else if (shim_read_name_is(message, "gormlin.webmcp.native.v1")) which = 3;
  else return 0;
  if (source != PID_RENDERER) {
    goCefWebMCPDropped(browser->get_identifier(browser), WEBMCP_DROP_NOT_PAGE_BROWSER, NULL, 0);
    return 1;
  }
  list = message->get_argument_list(message);
  if (list == NULL) return 1;
  if (which == 1) wmb_inbound(browser, frame, list);
  else if (which == 2) wmb_undeliverable(browser, frame, list);
  else wmb_native(browser, frame, list);
  list->base.release(&list->base);
  return 1;
}

/* 0 accepted, 1 unavailable, 2 stale (the handle's browser is not the one the
 * target names), 3 invalid. Runs on the CEF UI thread. */
int shim_webmcp_post(int handle, int expected_browser_id, const unsigned short* renderer,
                     int renderer_len, const unsigned short* context, int context_len,
                     const unsigned short* call_id, int call_len,
                     const unsigned short* body, int body_len) {
  cef_browser_t* browser = shim_table_get(handle);
  cef_frame_t* frame;
  cef_process_message_t* message;
  cef_list_value_t* list;
  shim_slot_t* slot;
  if (renderer == NULL || context == NULL || call_id == NULL || body == NULL ||
      renderer_len <= 0 || renderer_len > WEBMCP_TOKEN_CAP || context_len <= 0 ||
      context_len > WEBMCP_TOKEN_CAP || call_len <= 0 || call_len > WEBMCP_CALL_CAP ||
      body_len <= 0 || body_len > WEBMCP_CAP_HOST_BODY) return 3;
  slot = shim_slot_get(handle);
  if (browser == NULL || slot == NULL || !shim_kind_is_host_readable(slot->context_kind)) return 1;
  if (browser->get_identifier == NULL || browser->get_identifier(browser) != expected_browser_id)
    return 2;
  frame = browser->get_main_frame != NULL ? browser->get_main_frame(browser) : NULL;
  if (frame == NULL) return 1;
  message = shim_read_message("gormlin.webmcp.out.v1", 4);
  list = message != NULL ? message->get_argument_list(message) : NULL;
  if (list == NULL) {
    if (message != NULL) message->base.release(&message->base);
    frame->base.release(&frame->base);
    return 1;
  }
  shim_read_set_text(list, 0, renderer, renderer_len);
  shim_read_set_text(list, 1, context, context_len);
  shim_read_set_text(list, 2, call_id, call_len);
  shim_read_set_text(list, 3, body, body_len);
  list->base.release(&list->base);
  frame->send_process_message(frame, PID_RENDERER, message);
  frame->base.release(&frame->base);
  return 0;
}
