//go:build darwin

#include <stdlib.h>
#include <string.h>

#include "shim_internal.h"
#include "shim_process_switches.h"

/* Chromium uses its real "Safe Storage" Keychain item for cookies and saved
 * logins. The mock Keychain (a fixed key, so the profile is effectively
 * plaintext) is appended only when the operator passed --browser-mock-keychain,
 * which the host turns into GORMLIN_BROWSER_MOCK_KEYCHAIN=1 before CEF starts
 * so every helper process inherits it. The cef.host.start receipt reports it. */
void CEF_CALLBACK shim_app_on_before_command_line_processing(
    cef_app_t* self, const cef_string_t* process_type,
    struct _cef_command_line_t* command_line) {
  cef_string_t sw;
  const char* mock = getenv("GORMLIN_BROWSER_MOCK_KEYCHAIN");
  (void)self; (void)process_type;
  if (command_line == NULL) return;
  if (command_line->append_switch == NULL) goto done;
  shim_apply_callhome_switches(command_line);
  if (mock == NULL || strcmp(mock, "1") != 0) goto done;
  shim_set_str(&sw, SHIM_UTF16_LITERAL("use-mock-keychain"), 17);
  command_line->append_switch(command_line, &sw);
done:
  /* CEF hands this callback its own reference (app cpptoc; gormlin_bugs:591). */
  command_line->base.release(&command_line->base);
}
