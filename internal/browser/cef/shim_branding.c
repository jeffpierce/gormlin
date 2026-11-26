//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_branding.h"
#include "include/cef_version.h"
#include <stdio.h>

extern int goCefBrandBuildVersion(char* dest, int capacity);
extern int goCefBrandFullOverride(void);
extern void goCefBrandUserAgent(char* value, int full_override);

char shim_branding_user_agent[512];
static unsigned short user_agent_units[512];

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
  /* A full cef_settings_t.user_agent override strips Chromium's high-entropy
   * UA metadata, including opted-in HTTP headers. Only the witness uses it
   * to demonstrate that behavior. Production applies both values together
   * through per-page DevTools emulation. */
  if (!goCefBrandFullOverride()) return;
  for (int i = 0; i < length; i++)
    user_agent_units[i] = (unsigned char)shim_branding_user_agent[i];
  shim_set_str(&settings->user_agent, user_agent_units, length);
}

void shim_branding_started(void) {
  if (shim_branding_user_agent[0])
    goCefBrandUserAgent(shim_branding_user_agent, goCefBrandFullOverride());
}
