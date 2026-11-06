#ifndef CEF_SHIM_KEYCHAIN_DARWIN_H
#define CEF_SHIM_KEYCHAIN_DARWIN_H

/* The macOS Keychain item Chromium's os_crypt reads for the profile key
 * (cef_settings_t.keychain_service_name/keychain_account_name, CEF API 15600).
 * The host sets them before shim_start; empty names keep Chromium's default
 * "Chromium Safe Storage" item. Names are copied; at most 255 UTF-16 units. */
void shim_set_keychain_names(const unsigned short* service, int service_len,
                             const unsigned short* account, int account_len);

struct _cef_settings_t;
void shim_apply_keychain_names(struct _cef_settings_t* settings);

#endif /* CEF_SHIM_KEYCHAIN_DARWIN_H */
