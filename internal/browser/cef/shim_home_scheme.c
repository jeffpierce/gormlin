//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_home.h"

/* The broker and native renderer must register the same scheme flags. */
static int g_home_scheme_failed;

void CEF_CALLBACK shim_home_on_register_custom_schemes(
    cef_app_t* self, cef_scheme_registrar_t* registrar) {
  cef_string_t scheme;
  (void)self;
  if (registrar == NULL || registrar->add_custom_scheme == NULL) {
    g_home_scheme_failed = 1;
    return;
  }
  shim_set_str(&scheme, SHIM_UTF16_LITERAL("gormlin"), 7);
  if (!registrar->add_custom_scheme(
      registrar, &scheme,
      CEF_SCHEME_OPTION_STANDARD |
          CEF_SCHEME_OPTION_SECURE | CEF_SCHEME_OPTION_CORS_ENABLED |
          CEF_SCHEME_OPTION_FETCH_ENABLED))
    g_home_scheme_failed = 1;
}

int shim_home_scheme_registration_failed(void) { return g_home_scheme_failed; }
