//go:build darwin

#include <stdlib.h>
#include <string.h>

#include "shim_internal.h"
#include "shim_process_switches.h"

/* Chromium's own resolver (feature AsyncDns) sends its questions straight to
 * the DNS server, which in most homes is the router. macOS counts that as
 * traffic to the local network and asks "Allow Gormlin to find devices on local
 * networks?" at the first web address (gormlin_bugs:833). Without it Chromium
 * asks macOS's resolver, as the Go host does, and macOS asks nobody. The cost:
 * no DNS HTTPS records, so no Encrypted Client Hello and no HTTP/3 on the very
 * first connection to a site, unless its DNS server offers DNS over HTTPS. */
static const char k_own_resolver_feature[] = "AsyncDns";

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
  shim_append_switch_list(command_line, "disable-features", k_own_resolver_feature);
  if (getenv("GORMLIN_SCRATCH_RTC") != NULL) { /* scratch only: measures one way out */
    shim_append_switch_list(command_line, "disable-features", "WebRtcHideLocalIpsWithMdns");
    shim_append_switch_list(command_line, "webrtc-ip-handling-policy", "default_public_interface_only");
  }
  if (mock == NULL || strcmp(mock, "1") != 0) goto done;
  shim_set_str(&sw, SHIM_UTF16_LITERAL("use-mock-keychain"), 17);
  command_line->append_switch(command_line, &sw);
done:
  /* CEF hands this callback its own reference (app cpptoc; gormlin_bugs:591). */
  command_line->base.release(&command_line->base);
}
