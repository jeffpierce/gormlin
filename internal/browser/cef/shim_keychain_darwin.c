//go:build darwin

#include "shim_internal.h"
#include "shim_keychain_darwin.h"

#include <string.h>

/* Process-lifetime copies: cef_settings_t keeps views of these strings. */
static unsigned short g_service[256];
static int g_service_len;
static unsigned short g_account[256];
static int g_account_len;

static int copy_name(unsigned short* dst, const unsigned short* src, int len) {
  if (src == NULL || len <= 0 || len > 255) return 0;
  memcpy(dst, src, (size_t)len * sizeof(unsigned short));
  dst[len] = 0;
  return len;
}

void shim_set_keychain_names(const unsigned short* service, int service_len,
                             const unsigned short* account, int account_len) {
  g_service_len = copy_name(g_service, service, service_len);
  g_account_len = copy_name(g_account, account, account_len);
  if (g_service_len == 0 || g_account_len == 0) g_service_len = g_account_len = 0;
}

void shim_apply_keychain_names(struct _cef_settings_t* settings) {
  if (settings == NULL || g_service_len == 0) return;
  shim_set_str(&settings->keychain_service_name, g_service, g_service_len);
  shim_set_str(&settings->keychain_account_name, g_account, g_account_len);
}
