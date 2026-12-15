//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_branding.h"
#include "include/cef_version.h"
#include <stdio.h>

extern int goCefBrandBuildVersion(char* dest, int capacity);
extern int goCefBrandFullOverride(void);
extern void goCefBrandUserAgent(char* value, int full_override);
extern void goCefBrandRequestRetire(int browser_id);
extern void goCefBrandRequestOutcome(int browser_id, int navigation,
                                     int client_hints, const char* cause);

cef_value_t* (*p_cef_parse_json_buffer)(const void*, size_t,
                                        cef_json_parser_options_t);

char shim_branding_user_agent[512];
int shim_branding_page_enabled;
static unsigned short full_user_agent_units[512];

void shim_branding_settings(cef_settings_t* settings) {
  char build[256];
  int full_override = goCefBrandFullOverride();
  shim_branding_page_enabled = 0;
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
  shim_branding_page_enabled = !full_override;
  /* Leave Chromium's default product metadata intact. The page-specific
   * request and renderer hooks carry branding without changing workers or
   * other browser contexts. */
  if (full_override) {
    for (int i = 0; i < length; i++)
      full_user_agent_units[i] =
          (unsigned short)(unsigned char)shim_branding_user_agent[i];
    full_user_agent_units[length] = 0;
    shim_set_str(&settings->user_agent, full_user_agent_units, length);
  }
}

void shim_branding_started(void) {
  if (shim_branding_user_agent[0])
    goCefBrandUserAgent(shim_branding_user_agent, goCefBrandFullOverride());
}

/* UI thread, once a page browser has its ID: publish it for the IO-thread
 * request and worker hooks (shim_branding_page_ids.c). */
void shim_branding_create(int handle) {
  shim_slot_t* slot = shim_slot_get(handle);
  if (slot == NULL || slot->retiring || !shim_branding_page_enabled ||
      !shim_kind_is_page(slot->context_kind) || slot->browser_id <= 0) return;
  if (!shim_branding_page_id_add(slot->browser_id))
    goCefBrandRequestOutcome(slot->browser_id, 0, 0,
                             "page_request_registry_full");
}
void shim_branding_load(int handle, cef_frame_t* frame) {
  (void)handle; (void)frame;
}
void shim_branding_retire(int handle) {
  shim_slot_t* slot = shim_slot_get(handle);
  if (slot == NULL) return;
  shim_branding_page_id_remove(slot->browser_id);
  goCefBrandRequestRetire(slot->browser_id);
}
