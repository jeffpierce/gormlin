//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_branding.h"
#include "include/capi/cef_resource_bundle_handler_capi.h"

extern int goCefBrandingVersion(unsigned short* out, int capacity);
extern void goCefBrowserBranding(char* user_agent, char* brands, int name_status,
                                int version_length);

shim_pack_string_id_fn p_cef_id_for_pack_string_name;
shim_branding_snapshot_fn p_cef_gormlin_branding_snapshot;
static cef_resource_bundle_handler_t* g_branding;
static int product_name_id, short_product_name_id, product_logo_alt_id;
static int g_name_status;
static unsigned short g_version[256];
static int g_version_length;

static int CEF_CALLBACK get_browser_name(cef_resource_bundle_handler_t* self,
                                        int id, cef_string_t* value) {
  (void)self;
  if (id <= 0 || (id != product_name_id && id != short_product_name_id &&
                 id != product_logo_alt_id)) return 0;
  const unsigned short* name = SHIM_UTF16_LITERAL("Gormlin Chromium");
  shim_set_str(value, name, shim_utf16_length(name));
  return 1;
}

static cef_resource_bundle_handler_t* CEF_CALLBACK get_branding(cef_app_t* app) {
  (void)app;
  g_branding->base.add_ref(&g_branding->base);
  return g_branding;
}

static void CEF_CALLBACK branding_command_line(cef_app_t* app,
    const cef_string_t* process_type, cef_command_line_t* command_line) {
  shim_app_on_before_command_line_processing(app, process_type, command_line);
  if (g_version_length == 0) return;
  cef_string_t name, version;
  shim_set_str(&name, SHIM_UTF16_LITERAL("gormlin-version"), 15);
  shim_set_str(&version, g_version, g_version_length);
  command_line->append_switch_with_value(command_line, &name, &version);
}

void shim_apply_branding(cef_app_t* app) {
  if (p_cef_id_for_pack_string_name != NULL) {
    product_name_id = p_cef_id_for_pack_string_name("IDS_PRODUCT_NAME");
    short_product_name_id = p_cef_id_for_pack_string_name("IDS_SHORT_PRODUCT_NAME");
    product_logo_alt_id = p_cef_id_for_pack_string_name("IDS_SHORT_PRODUCT_LOGO_ALT_TEXT");
    if (product_name_id > 0) {
      if (g_branding == NULL) g_branding = shim_rc_new(sizeof(*g_branding));
      g_name_status = g_branding != NULL ? 1 : -1;
    }
  }
  if (g_name_status > 0) {
    g_branding->get_localized_string = get_browser_name;
    app->get_resource_bundle_handler = get_branding;
  }

  g_version_length = goCefBrandingVersion(g_version, sizeof(g_version) / sizeof(g_version[0]));
  app->on_before_command_line_processing = branding_command_line;
}

static void report_branding(const char* user_agent, const char* brands) {
  goCefBrowserBranding((char*)user_agent, (char*)brands, g_name_status,
                      g_version_length);
}

void shim_report_branding(void) {
  if (p_cef_gormlin_branding_snapshot) {
    p_cef_gormlin_branding_snapshot(report_branding);
  } else {
    report_branding(NULL, NULL);
  }
}
