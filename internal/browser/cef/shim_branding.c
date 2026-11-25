//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_branding.h"
#include "include/capi/cef_resource_bundle_handler_capi.h"

extern int goCefBrowserProduct(unsigned short* out, int capacity, int name_status);

shim_pack_string_id_fn p_cef_id_for_pack_string_name;
static cef_resource_bundle_handler_t* g_branding;
static int product_name_id, short_product_name_id, product_logo_alt_id;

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

void shim_apply_branding(cef_app_t* app, cef_settings_t* settings) {
  int name_status = 0;
  if (p_cef_id_for_pack_string_name != NULL) {
    product_name_id = p_cef_id_for_pack_string_name("IDS_PRODUCT_NAME");
    short_product_name_id = p_cef_id_for_pack_string_name("IDS_SHORT_PRODUCT_NAME");
    product_logo_alt_id = p_cef_id_for_pack_string_name("IDS_SHORT_PRODUCT_LOGO_ALT_TEXT");
    if (product_name_id > 0) {
      if (g_branding == NULL) g_branding = shim_rc_new(sizeof(*g_branding));
      name_status = g_branding != NULL ? 1 : -1;
    }
  }
  if (name_status > 0) {
    g_branding->get_localized_string = get_browser_name;
    app->get_resource_bundle_handler = get_branding;
  }

  /* Using the product slot keeps Chromium's UA-CH metadata. A full user_agent
   * override can blank the metadata. Chromium appends Safari after this slot. */
  static unsigned short product[256];
  int length = goCefBrowserProduct(product, sizeof(product) / sizeof(product[0]),
                                   name_status);
  shim_set_str(&settings->user_agent_product, product, length);
}
