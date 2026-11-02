//go:build windows || darwin || linux

#include "shim_internal.h"

/* Content-profile password preferences, applied once when the content request
 * context finishes initializing (UI thread, as set_preference requires).
 *
 * Password saving stays on (Chrome's default). The one preference set is
 * password_manager.biometric_authentication_filling: Chrome asks the OS for
 * Windows Hello / Touch ID before filling a saved password. Chrome registers
 * it on Windows and macOS only, so Linux (and any CEF build that omits it)
 * reports the rejection; the host logs the result in cef.request_contexts.ready. */

cef_value_t* (*p_cef_value_create)(void);

static int g_reauth_status = 0; /* 0 not attempted, 1 set, 2 rejected */
static char g_reauth_cause[160];

static void record(int status, const char* cause) {
  size_t i = 0;
  for (; cause != NULL && cause[i] != '\0' && i < sizeof(g_reauth_cause) - 1; i++)
    g_reauth_cause[i] = cause[i];
  g_reauth_cause[i] = '\0';
  __atomic_store_n(&g_reauth_status, status, __ATOMIC_RELEASE);
}

void shim_profile_prefs_apply(cef_request_context_t* context) {
  static const char name_ascii[] = "password_manager.biometric_authentication_filling";
  unsigned short name_wide[sizeof(name_ascii)];
  cef_string_t name, error;
  cef_value_t* value;
  size_t i;
  if (context == NULL || context->base.set_preference == NULL) {
    record(2, "request context has no preference manager");
    return;
  }
  if (p_cef_value_create == NULL) {
    record(2, "cef_value_create export is missing");
    return;
  }
  for (i = 0; i < sizeof(name_ascii); i++) name_wide[i] = (unsigned char)name_ascii[i];
  shim_set_str(&name, name_wide, (int)sizeof(name_ascii) - 1);
  memset(&error, 0, sizeof(error));
  value = p_cef_value_create();
  if (value == NULL) {
    record(2, "cef_value_create returned null");
    return;
  }
  value->set_bool(value, 1);
  if (context->base.set_preference(&context->base, &name, value, &error)) {
    record(1, "");
  } else {
    char cause[160];
    size_t n = 0;
    for (; error.str != NULL && n < error.length && n < sizeof(cause) - 1; n++)
      cause[n] = error.str[n] < 128 ? (char)error.str[n] : '?';
    cause[n] = '\0';
    record(2, n > 0 ? cause : "preference was rejected");
  }
  if (error.dtor != NULL) error.dtor(error.str);
  /* set_preference consumed value's only reference (C API parameter transfer);
   * releasing it again called through the freed wrapper (0xc0000005 here). */
}

int shim_profile_reauth_status(char* cause, int cause_len) {
  int status = __atomic_load_n(&g_reauth_status, __ATOMIC_ACQUIRE);
  int i = 0;
  if (cause != NULL && cause_len > 0) {
    for (; g_reauth_cause[i] != '\0' && i < cause_len - 1; i++) cause[i] = g_reauth_cause[i];
    cause[i] = '\0';
  }
  return status;
}
