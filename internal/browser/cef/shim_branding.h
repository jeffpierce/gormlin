#ifndef CEF_SHIM_BRANDING_H
#define CEF_SHIM_BRANDING_H

/* Gormlin identifies itself through CEF's native product token, set once in
 * cef_settings_t before CefInitialize. Chromium then builds the User-Agent for
 * every request and every JavaScript realm from that one value; nothing in a
 * page, worker or request is rewritten (gormlin_bugs:733). */
void shim_branding_settings(cef_settings_t* settings);
void shim_branding_started(void);

#endif
