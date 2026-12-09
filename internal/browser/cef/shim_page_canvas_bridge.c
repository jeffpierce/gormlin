//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_page_canvas_bridge.h"

enum { CANVAS_CAUSE_CONTEXT = 1, CANVAS_CAUSE_REPORT, CANVAS_CAUSE_EVAL };

int shim_page_canvas_browser_message(cef_browser_t* browser, cef_frame_t* frame,
    cef_process_id_t source, cef_process_message_t* message) {
  cef_list_value_t* args;
  int id = 0, scheme = 0, cause = 0;
  if (!shim_read_name_is(message, "gormlin.page_canvas.result.v1")) return 0;
  if (source != PID_RENDERER || !browser || !frame || !frame->is_main || !frame->is_main(frame) ||
      !message->get_argument_list) return 1;
  args = message->get_argument_list(message);
  if (!args || shim_read_arg_int(args, 0, &id) != 1 ||
      shim_read_arg_int(args, 1, &scheme) != 1 || shim_read_arg_int(args, 2, &cause) != 1) {
    if (args) args->base.release(&args->base);
    shim_page_canvas_renderer_result(browser, id, 0, CANVAS_CAUSE_EVAL);
    return 1;
  }
  args->base.release(&args->base);
  shim_page_canvas_renderer_result(browser, id, scheme, cause);
  return 1;
}
