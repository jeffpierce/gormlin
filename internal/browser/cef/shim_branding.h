#ifndef GORMLIN_CEF_SHIM_BRANDING_H
#define GORMLIN_CEF_SHIM_BRANDING_H

struct _cef_app_t;
typedef int (*shim_pack_string_id_fn)(const char* name);
typedef void (*shim_branding_snapshot_fn)(void (*report)(const char*, const char*));
extern shim_pack_string_id_fn p_cef_id_for_pack_string_name;
extern shim_branding_snapshot_fn p_cef_gormlin_branding_snapshot;
void shim_apply_branding(struct _cef_app_t* app);
void shim_report_branding(void);

#endif
