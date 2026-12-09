#ifndef CEF_SHIM_BRANDING_H
#define CEF_SHIM_BRANDING_H

/* The full setting is a borrowed, process-lifetime string. */
void shim_branding_settings(cef_settings_t* settings);
void shim_branding_started(void);
void shim_branding_create(int handle);
void shim_branding_load(int handle, cef_frame_t* frame);
void shim_branding_retire(int handle);
void shim_branding_render_created(cef_browser_t* browser, cef_frame_t* frame,
                                  cef_v8context_t* context);
int shim_branding_render_message(cef_browser_t* browser, cef_frame_t* frame,
                                 cef_process_id_t source,
                                 cef_process_message_t* message);
int shim_branding_page_config(cef_browser_t* browser, int* enabled,
                              char suffix[128]);
int shim_branding_page_allowed(cef_browser_t* browser);
void CEF_CALLBACK shim_branding_frame_attached(cef_frame_handler_t* self,
    cef_browser_t* browser, cef_frame_t* frame, int reattached);
void shim_branding_render_retire(int browser_id);
int shim_branding_browser_message(cef_browser_t* browser, cef_frame_t* frame,
                                  cef_process_id_t source,
                                  cef_process_message_t* message);
int shim_branding_request_headers(int browser_id, cef_frame_t* frame,
                                  cef_request_t* request, int navigation);
cef_response_filter_t* CEF_CALLBACK shim_branding_worker_filter(
    cef_resource_request_handler_t* self, cef_browser_t* browser,
    cef_frame_t* frame, cef_request_t* request, cef_response_t* response);
int shim_branding_worker_build_script(char* out, size_t capacity);
size_t shim_branding_worker_directive_end(const unsigned char* source,
                                          size_t length);
extern char shim_branding_user_agent[512];

struct _cef_value_t;
extern struct _cef_value_t* (*p_cef_parse_json_buffer)(const void*, size_t,
                                                       cef_json_parser_options_t);

#endif
