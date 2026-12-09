//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_branding.h"
#include "include/cef_version.h"
#include <stdio.h>

extern int goCefBrandBuildVersion(char* dest, int capacity);
extern int goCefBrandFullOverride(void);
extern void goCefBrandUserAgent(char* value, int full_override);
extern void goCefBrandRequestRetire(int browser_id);

cef_value_t* (*p_cef_parse_json_buffer)(const void*, size_t,
                                        cef_json_parser_options_t);

char shim_branding_user_agent[512];
static unsigned short product_units[128];

void shim_branding_settings(cef_settings_t* settings) {
  char build[256];
  if (!goCefBrandBuildVersion(build, sizeof(build))) return;
  /* Chromium's reduced desktop UA freezes the OS and the version triplet.
   * The macOS token is Intel even on Apple Silicon. */
#if defined(_WIN32)
  const char* platform = "Windows NT 10.0; Win64; x64";
#elif defined(__APPLE__)
  const char* platform = "Macintosh; Intel Mac OS X 10_15_7";
#else
  const char* platform = "X11; Linux x86_64";
#endif
  int length = snprintf(shim_branding_user_agent, sizeof(shim_branding_user_agent),
      "Mozilla/5.0 (%s) AppleWebKit/537.36 (KHTML, like Gecko) "
      "Chrome/%d.0.0.0 Safari/537.36 Gormlin/%s",
      platform, CHROME_VERSION_MAJOR, build);
  if (length <= 0 || length >= (int)sizeof(shim_branding_user_agent)) {
    shim_branding_user_agent[0] = 0;
    return;
  }
  /* Keep Chromium's native product token. A process-wide user_agent override
   * strips UA-CH and changes service workers; page branding is applied by the
   * renderer and request handlers instead. */
  char product[128];
  int product_length = snprintf(product, sizeof(product), "Chrome/%d.0.0.0",
                                CHROME_VERSION_MAJOR);
  if (product_length <= 0 || product_length >= (int)sizeof(product)) {
    shim_branding_user_agent[0] = 0;
    return;
  }
  for (int i = 0; i < product_length; i++)
    product_units[i] = (unsigned short)(unsigned char)product[i];
  product_units[product_length] = 0;
  if (goCefBrandFullOverride()) {
    unsigned short user_agent_units[512];
    for (int i = 0; i < length; i++)
      user_agent_units[i] = (unsigned short)(unsigned char)shim_branding_user_agent[i];
    shim_set_str(&settings->user_agent, user_agent_units, length);
  } else {
    shim_set_str(&settings->user_agent_product, product_units, product_length);
  }
}

void shim_branding_started(void) {
  if (shim_branding_user_agent[0])
    goCefBrandUserAgent(shim_branding_user_agent, goCefBrandFullOverride());
}

void shim_branding_create(int handle) { (void)handle; }
void shim_branding_load(int handle, cef_frame_t* frame) {
  (void)handle; (void)frame;
}
void shim_branding_retire(int handle) {
  shim_slot_t* slot = shim_slot_get(handle);
  if (slot != NULL) goCefBrandRequestRetire(slot->browser_id);
}
