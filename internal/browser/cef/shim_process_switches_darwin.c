//go:build darwin

#include "shim_internal.h"

/* Pre-polish builds use Chromium's mock Keychain so browser storage never
 * opens password dialogs from an unsigned local app. */
void CEF_CALLBACK shim_app_on_before_command_line_processing(
    cef_app_t* self, const cef_string_t* process_type,
    struct _cef_command_line_t* command_line) {
  cef_string_t sw;
  (void)self; (void)process_type;
  if (command_line == NULL || command_line->append_switch == NULL) return;
  shim_set_str(&sw, SHIM_UTF16_LITERAL("use-mock-keychain"), 17);
  command_line->append_switch(command_line, &sw);
}
