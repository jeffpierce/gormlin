#ifndef GORMLIN_SHIM_PAGE_CANVAS_BRIDGE_H
#define GORMLIN_SHIM_PAGE_CANVAS_BRIDGE_H

int shim_page_canvas_browser_message(cef_browser_t* browser, cef_frame_t* frame,
    cef_process_id_t source, cef_process_message_t* message);
int shim_page_canvas_render_message(cef_browser_t* browser, cef_frame_t* frame,
    cef_process_id_t source, cef_process_message_t* message);
void shim_page_canvas_renderer_result(cef_browser_t* browser, int request_id,
    int scheme, int cause);

#endif
