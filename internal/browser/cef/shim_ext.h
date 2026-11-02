#ifndef CEF_SHIM_EXT_H
#define CEF_SHIM_EXT_H

/* Live browser extensions (included from shim_internal.h). Wire, versioned in
 * the name:
 *   browser  -> renderer gormlin.ext.run.v1    [call_id, script]
 *   renderer -> browser  gormlin.ext.result.v1 [call_id, ok, payload]
 * The renderer runs the script in the control page's main world; the script's
 * own __gormlinExtDone(call_id, ok, payload) call produces the result.
 * call_id "event" is Chrome's own change notification. */

#define EXT_CALL_CAP 64
#define EXT_SCRIPT_CAP (256 * 1024)
#define EXT_RESULT_CAP (1024 * 1024)
#define EXT_FOLDER_CAP 4096

typedef cef_string_list_t (*fp_string_list_alloc_t)(void);
typedef void (*fp_string_list_append_t)(cef_string_list_t, const cef_string_t*);
typedef void (*fp_string_list_free_t)(cef_string_list_t);
extern fp_string_list_alloc_t p_cef_string_list_alloc;
extern fp_string_list_append_t p_cef_string_list_append;
extern fp_string_list_free_t p_cef_string_list_free;

/* shim_ext_browser.c: return 1 when handled */
int shim_ext_browser_message(cef_browser_t* browser, cef_frame_t* frame,
    cef_process_id_t source, cef_process_message_t* message);
void shim_ext_load_end(cef_browser_t* browser, cef_frame_t* frame, int handle);
void shim_ext_dialog_install(cef_client_t* client);
int shim_ext_is_control(int handle);
void shim_ext_adopt_pending(int handle); /* Mac: mark the control browser at creation */
void shim_ext_load_error(int handle, int code, const cef_string_t* text);

/* shim_ext_render.c (renderer process): returns 1 when handled */
int shim_ext_render_message(cef_browser_t* browser, cef_frame_t* frame,
    cef_process_id_t source, cef_process_message_t* message);

#endif
