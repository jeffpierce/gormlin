#ifndef GORMLIN_CEF_SHIM_BRANDING_H
#define GORMLIN_CEF_SHIM_BRANDING_H

struct _cef_app_t;
struct _cef_settings_t;
typedef int (*shim_pack_string_id_fn)(const char* name);
extern shim_pack_string_id_fn p_cef_id_for_pack_string_name;
void shim_apply_branding(struct _cef_app_t* app, struct _cef_settings_t* settings);

#endif
