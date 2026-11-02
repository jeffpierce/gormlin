#ifndef CEF_SHIM_READ_INTERNAL_H
#define CEF_SHIM_READ_INTERNAL_H

/* Included at the end of shim_internal.h: the page-read process-message channel. */
int shim_read_client_process_message(cef_client_t* self,
    cef_browser_t* browser, cef_frame_t* frame, cef_process_id_t source_process,
    cef_process_message_t* message);
void shim_read_install_client(cef_client_t* client);
cef_render_process_handler_t* CEF_CALLBACK shim_read_get_render_process_handler(
    cef_app_t* self);
void shim_read_render_init(void);
int shim_read_render_message(cef_render_process_handler_t* self,
    cef_browser_t* browser, cef_frame_t* frame, cef_process_id_t source_process,
    cef_process_message_t* message);
int shim_read_name_is(cef_process_message_t* message, const char* name);
int shim_read_arg_text(cef_list_value_t* list, size_t index, int cap,
    unsigned short** out, int* length);
int shim_read_arg_int(cef_list_value_t* list, size_t index, int* out);
cef_process_message_t* shim_read_message(const char* name, size_t argc);
int shim_read_set_text(cef_list_value_t* list, size_t index,
    const unsigned short* text, int length);

#endif /* CEF_SHIM_READ_INTERNAL_H */
