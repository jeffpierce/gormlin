//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_read_render_private.h"
#include "shim_input_observe.h"

extern void goCefInputObservation(int handle, int browser_id,
    const unsigned short* frame, int frame_len,
    const unsigned short* request, int request_len,
    const unsigned short* renderer, int renderer_len,
    const unsigned short* context, int context_len, int status);

static cef_frame_t* input_frame(int handle, int browser_id) {
  shim_slot_t* slot = shim_slot_get(handle);
  cef_browser_t* browser = shim_table_get(handle);
  if (!slot || !(shim_kind_is_host_readable(slot->context_kind) || slot->context_kind == SHIM_CONTEXT_AGENT) ||
      !browser || (browser_id > 0 && browser->get_identifier(browser) != browser_id))
    return NULL;
  return browser->get_main_frame(browser);
}

static void free_frame_id(cef_string_userfree_t id) {
  if (id != NULL) p_cef_string_userfree_utf16_free((void*)id);
}

static int input_frame_matches(cef_frame_t* frame, const unsigned short* expected,
                               int expected_len) {
  cef_string_userfree_t id;
  int same;
  if (!frame || !expected || expected_len <= 0) return 0;
  id = frame->get_identifier(frame);
  same = id != NULL && id->length == (size_t)expected_len &&
         memcmp(id->str, expected, id->length * sizeof(unsigned short)) == 0;
  free_frame_id(id);
  return same;
}

int shim_input_observe_matches(int handle, int browser_id,
    const unsigned short* frame, int frame_len) {
  cef_frame_t* actual = input_frame(handle, browser_id);
  int same = input_frame_matches(actual, frame, frame_len);
  if (actual) actual->base.release(&actual->base);
  return same;
}

int shim_input_observe_arm(int handle, const unsigned short* request, int request_len,
    int browser_id, const unsigned short* frame, int frame_len,
    const unsigned short* renderer, int renderer_len,
    const unsigned short* context, int context_len,
    int kind, int spec1, int spec2, int spec3) {
  cef_frame_t* target = input_frame(handle, browser_id);
  cef_process_message_t* message = NULL;
  cef_list_value_t* args = NULL;
  int status = SHIM_INPUT_ARM_UNAVAILABLE;
  double zoom_level = 0.0;
  if (!target) return status;
  if (browser_id > 0 && !input_frame_matches(target, frame, frame_len)) {
    status = SHIM_INPUT_ARM_STALE;
    goto done;
  }
  if (kind == 1) {
    shim_zoom_state_t zoom;
    if (shim_zoom_observe(handle, &zoom) != 0) goto done;
    /* CEF takes view DIPs. Blink's client coordinates remove page zoom;
     * display scale is already accounted for by using DIPs. */
    zoom_level = zoom.level;
  }
  message = shim_read_message("gormlin.input.arm.v1", 8);
  if (!message) goto done;
  args = message->get_argument_list(message);
  if (!args || !shim_read_set_text(args, 0, request, request_len) ||
      !shim_read_set_text(args, 1, renderer, renderer_len) ||
      !shim_read_set_text(args, 2, context, context_len) ||
      !args->set_int(args, 3, kind) || !args->set_int(args, 4, spec1) ||
      !args->set_int(args, 5, spec2) || !args->set_int(args, 6, spec3) ||
      !args->set_double(args, 7, zoom_level)) goto done;
  args->base.release(&args->base);
  args = NULL;
  target->send_process_message(target, PID_RENDERER, message);
  message = NULL;
  status = SHIM_INPUT_ARM_SENT;
done:
  if (args) args->base.release(&args->base);
  if (message) message->base.release(&message->base);
  target->base.release(&target->base);
  return status;
}

/* The envelope is supplied by CEF. The incoming frame can be retired by a
 * click-triggered navigation before the ack arrives, so compare its identity
 * to the reservation in Go, independent of which frame is now current. */
int shim_input_observe_browser_message(cef_browser_t* browser, cef_frame_t* frame,
    cef_process_id_t source, cef_process_message_t* message) {
  int handle, bid, status = 0, request_len = 0, renderer_len = 0, context_len = 0;
  unsigned short *request = NULL, *renderer = NULL, *context = NULL;
  cef_list_value_t* args = NULL;
  cef_string_userfree_t id = NULL;
  if (source != PID_RENDERER || !shim_read_name_is(message, "gormlin.input.ack.v1"))
    return 0;
  if (!browser || !frame || !frame->is_main(frame)) return 1;
  bid = browser->get_identifier(browser);
  handle = shim_table_find_by_browser_id(bid);
  if (handle <= 0) return 1;
  args = message->get_argument_list(message);
  if (!args || args->get_size(args) != 4 ||
      shim_read_arg_text(args, 0, READ_TOKEN_CAP, &request, &request_len) != 0 ||
      shim_read_arg_text(args, 1, READ_TOKEN_CAP, &renderer, &renderer_len) != 0 ||
      shim_read_arg_text(args, 2, READ_TOKEN_CAP, &context, &context_len) != 0 ||
      !shim_read_arg_int(args, 3, &status) || status < 1 || status > 4)
    goto done;
  id = frame->get_identifier(frame);
  if (!id || !id->length || id->length > READ_FRAME_CAP) goto done;
  goCefInputObservation(handle, bid, id->str, (int)id->length,
      request, request_len, renderer, renderer_len, context, context_len, status);
done:
  free_frame_id(id);
  if (args) args->base.release(&args->base);
  free(request); free(renderer); free(context);
  return 1;
}
