#ifndef GORMLIN_SHIM_PAGE_CANVAS_BRIDGE_H
#define GORMLIN_SHIM_PAGE_CANVAS_BRIDGE_H

enum {
  CANVAS_CAUSE_NONE = 0, CANVAS_CAUSE_CONTEXT_UNAVAILABLE,
  CANVAS_CAUSE_HANDLER_ALLOCATION, CANVAS_CAUSE_REPORT_FUNCTION_CREATE,
  CANVAS_CAUSE_SCRIPT_TOO_LONG, CANVAS_CAUSE_SCRIPT_EVALUATION,
  CANVAS_CAUSE_RUNNER_FUNCTION_CREATE, CANVAS_CAUSE_REPORT_FUNCTION_MISSING,
  CANVAS_CAUSE_INVALID_SCHEME, CANVAS_CAUSE_PROBE_EXCEPTION,
  CANVAS_CAUSE_PROBE_EXECUTION, CANVAS_CAUSE_REQUEST_LIMIT, CANVAS_CAUSE_BAD_REQUEST
};

int shim_page_canvas_browser_message(cef_browser_t* browser, cef_frame_t* frame,
    cef_process_id_t source, cef_process_message_t* message);
int shim_page_canvas_render_message(cef_browser_t* browser, cef_frame_t* frame,
    cef_process_id_t source, cef_process_message_t* message);
void shim_page_canvas_render_context_created(cef_browser_t* browser,
    cef_frame_t* frame, cef_v8context_t* context);
void shim_page_canvas_render_context_released(cef_v8context_t* context);
void shim_page_canvas_schedule_deadline(int handle, int request_id);
void shim_page_canvas_deadline_dispatch(int handle, int request_id);
void shim_page_canvas_deadline_failed(int handle, int request_id, const char* cause);
void shim_page_canvas_renderer_result(cef_browser_t* browser, int request_id,
    int scheme, int cause, const unsigned short* detail, int detail_len);

#endif
