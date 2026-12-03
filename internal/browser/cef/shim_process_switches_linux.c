//go:build linux

#include <stdlib.h>
#include <string.h>

#include "shim_internal.h"
#include "shim_process_switches.h"

/* Page locations come from the desktop's location service through
 * xdg-desktop-portal (org.freedesktop.portal.Location, which asks GeoClue),
 * as Chromium uses the system service on Windows and macOS. Chromium's Linux
 * default is its Google network provider, which needs a Google API key this
 * build does not carry, so every position request failed; PlatformOnly has no
 * network fallback, so Chromium never sends a location request of its own. */
static const char k_location_features[] =
    "LocationProviderManager:LocationProviderManagerMode/PlatformOnly";

const char* shim_linux_location_features(void) { return k_location_features; }

/* Chromium stores cookies and saved logins through the password store the host
 * chose before CEF started: GORMLIN_BROWSER_PASSWORD_STORE is "gnome-libsecret"
 * when the Secret Service answered, "basic" when it did not (the host logs the
 * cause in the cef.host.start receipt). Helper processes inherit it. */
void CEF_CALLBACK shim_app_on_before_command_line_processing(
    cef_app_t* self, const cef_string_t* process_type,
    struct _cef_command_line_t* command_line) {
  cef_string_t sw, value;
  unsigned short wide[32];
  const char* store = getenv("GORMLIN_BROWSER_PASSWORD_STORE");
  int n = 0;
  (void)self; (void)process_type;
  if (command_line == NULL) return;
  if (command_line->append_switch_with_value == NULL) goto done;
  shim_apply_callhome_switches(command_line);
  shim_append_switch_list(command_line, "enable-features", k_location_features);
  if (store == NULL) goto done;
  for (; store[n] != '\0' && n < 31; n++) wide[n] = (unsigned char)store[n];
  shim_set_str(&sw, SHIM_UTF16_LITERAL("password-store"), 14);
  shim_set_str(&value, wide, n);
  command_line->append_switch_with_value(command_line, &sw, &value);
done:
  /* CEF hands this callback its own reference (app cpptoc; gormlin_bugs:591). */
  command_line->base.release(&command_line->base);
}
