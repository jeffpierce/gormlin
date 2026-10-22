#ifndef CEF_SHIM_CONTEXT_MENU_INTERNAL_H
#define CEF_SHIM_CONTEXT_MENU_INTERNAL_H

extern void goCefContextMenuEvent(int handle, int event_kind, int context_kind,
    long long frame_id, const unsigned short* target, int target_len);
extern void goCefContextMenuClipboardResult(int handle,
    const unsigned short* operation_id, int operation_len, int action,
    const unsigned short* outcome, int outcome_len,
    const unsigned short* cause, int cause_len, int png_bytes, int width,
    int height);

int shim_context_menu_browser_message(cef_browser_t* browser,
    cef_frame_t* frame, cef_process_id_t source, cef_process_message_t* message);
int shim_context_menu_render_message(cef_browser_t* browser,
    cef_frame_t* frame, cef_process_id_t source, cef_process_message_t* message);
cef_v8value_t* shim_context_menu_create_report_function(void);
void shim_context_menu_report_setup_failure(cef_frame_t* frame,
    const unsigned short* operation, int operation_len, int action,
    const unsigned short* cause);
int shim_context_menu_image_start(int handle, long long frame_id,
    const unsigned short* operation, int operation_len,
    const unsigned short* url, int url_len);
int shim_context_menu_effect_take(int handle, long long frame_id, int action,
    const unsigned short* id, int length);
int shim_context_menu_effect_send(cef_frame_t* frame,
    const unsigned short* operation, int operation_len, int action,
    const unsigned short* value, int value_len,
    const unsigned short* outcome, int outcome_len,
    const unsigned short* cause, int cause_len, int png_bytes,
    int width, int height);
void shim_context_menu_effect_fail(int handle, long long frame_id,
    const unsigned short* operation, int operation_len, int action,
    const unsigned short* cause, int cause_len);

#endif
