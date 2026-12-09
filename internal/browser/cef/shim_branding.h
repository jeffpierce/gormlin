#ifndef CEF_SHIM_BRANDING_H
#define CEF_SHIM_BRANDING_H

/* The full setting is a borrowed, process-lifetime string. */
void shim_branding_settings(cef_settings_t* settings);
void shim_branding_started(void);
void shim_branding_create(int handle);
void shim_branding_load(int handle, cef_frame_t* frame);
void shim_branding_retire(int handle);
int shim_site_worker_bypass(int handle, int request_id, int bypass);
extern char shim_branding_user_agent[512];

struct _cef_value_t;
extern struct _cef_value_t* (*p_cef_parse_json_buffer)(const void*, size_t,
                                                       cef_json_parser_options_t);

#endif
