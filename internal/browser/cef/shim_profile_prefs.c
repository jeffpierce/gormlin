//go:build windows || darwin || linux

#include <stdio.h>
#include <stdlib.h>
#include "shim_internal.h"
#include "shim_proxy_relay.h"

/* Content-profile preferences, applied once when the content request context
 * finishes initializing (UI thread, as set_preference requires). The host logs
 * each result in cef.request_contexts.ready.
 *
 * Password saving stays on (Chrome's default). The password preference set is
 * password_manager.biometric_authentication_filling: Chrome asks the OS for
 * Windows Hello / Touch ID before filling a saved password. Chrome registers
 * it on Windows and macOS only, so Linux (and any CEF build that omits it)
 * reports the rejection.
 *
 * download_bubble.partial_view_enabled is turned off because Gormlin owns the
 * downloads UI. A Chrome-style browser's download bubble watches every profile
 * download, including ones shim_download.c continues itself, and opens its
 * partial view when a download completes; with no Chrome toolbar to anchor
 * it, it appeared as a separate "Recent download history" window. CEF's
 * download handler has no per-download UI choice; this is Chrome's own "Show
 * downloads when they're done" setting, and with it off the partial view has
 * no items and Chrome does not open the bubble.
 *
 * safebrowsing.enabled is turned off because Chrome's check of a downloaded
 * archive or program reports it to sb-ssl.google.com by itself. Google answers
 * this build's key ("dummytoken") with HTTP 400, so the check never protected
 * anyone.
 *
 * The secure profile (in memory) additionally turns off password saving and
 * auto sign-in, address and card autofill, and the download bubble, so no
 * Chrome feature offers to keep what the operator types or downloads there. The
 * download check is off there too. */

cef_value_t* (*p_cef_value_create)(void);

typedef struct {
  int status; /* 0 not attempted, 1 set, 2 rejected */
  char cause[160];
} pref_result_t;

static pref_result_t g_reauth, g_download_bubble, g_download_check;

/* Secure-profile preferences, in the order shim_secure_pref_status reports. */
static const char* const g_secure_names[SHIM_SECURE_PREF_COUNT] = {
    "credentials_enable_service", "credentials_enable_autosignin",
    "autofill.profile_enabled", "autofill.credit_card_enabled",
    "download_bubble.partial_view_enabled", "safebrowsing.enabled"};
static pref_result_t g_secure[SHIM_SECURE_PREF_COUNT];

static void record(pref_result_t* r, int status, const char* cause) {
  size_t i = 0;
  for (; cause != NULL && cause[i] != '\0' && i < sizeof(r->cause) - 1; i++)
    r->cause[i] = cause[i];
  r->cause[i] = '\0';
  __atomic_store_n(&r->status, status, __ATOMIC_RELEASE);
}

static void set_bool_pref(cef_request_context_t* context,
                          const char* name_ascii, int on, pref_result_t* r) {
  unsigned short name_wide[96];
  cef_string_t name, error;
  cef_value_t* value;
  int n = 0;
  if (context == NULL || context->base.set_preference == NULL) {
    record(r, 2, "request context has no preference manager");
    return;
  }
  if (p_cef_value_create == NULL) {
    record(r, 2, "cef_value_create export is missing");
    return;
  }
  for (; name_ascii[n] != '\0' && n < (int)(sizeof(name_wide) / sizeof(name_wide[0])); n++)
    name_wide[n] = (unsigned char)name_ascii[n];
  shim_set_str(&name, name_wide, n);
  memset(&error, 0, sizeof(error));
  value = p_cef_value_create();
  if (value == NULL) {
    record(r, 2, "cef_value_create returned null");
    return;
  }
  value->set_bool(value, on);
  if (context->base.set_preference(&context->base, &name, value, &error)) {
    record(r, 1, "");
  } else {
    char cause[160];
    size_t k = 0;
    for (; error.str != NULL && k < error.length && k < sizeof(cause) - 1; k++)
      cause[k] = error.str[k] < 128 ? (char)error.str[k] : '?';
    cause[k] = '\0';
    record(r, 2, k > 0 ? cause : "preference was rejected");
  }
  if (error.dtor != NULL) error.dtor(error.str);
  /* set_preference consumed value's only reference (C API parameter transfer);
   * releasing it again called through the freed wrapper (0xc0000005 here). */
}

int shim_profile_is_dark(cef_request_context_t* context) {
  return context && context->get_chrome_color_scheme_mode &&
      context->get_chrome_color_scheme_mode(context) == CEF_COLOR_VARIANT_DARK;
}

void shim_profile_prefs_apply(cef_request_context_t* context) {
  if (context->set_chrome_color_scheme && context->get_chrome_color_scheme_color) {
    cef_color_t accent = context->get_chrome_color_scheme_color(context);
    context->set_chrome_color_scheme(context, CEF_COLOR_VARIANT_DARK, accent);
  }
  shim_proxy_clear_stale(context);
  set_bool_pref(context, "password_manager.biometric_authentication_filling", 1, &g_reauth);
  set_bool_pref(context, "download_bubble.partial_view_enabled", 0, &g_download_bubble);
  set_bool_pref(context, "safebrowsing.enabled", 0, &g_download_check);
  if (getenv("GORMLIN_SCRATCH_RTC") != NULL && p_cef_value_create != NULL) {
    unsigned short wn[64], wv[64];
    cef_string_t name, text, error;
    cef_value_t* value = p_cef_value_create();
    int n = 0, m = 0, ok;
    for (const char* p = "webrtc.ip_handling_policy"; *p; p++) wn[n++] = (unsigned char)*p;
    for (const char* p = "default_public_interface_only"; *p; p++) wv[m++] = (unsigned char)*p;
    shim_set_str(&name, wn, n);
    shim_set_str(&text, wv, m);
    memset(&error, 0, sizeof(error));
    value->set_string(value, &text);
    ok = context->base.set_preference(&context->base, &name, value, &error);
    fprintf(stderr, "SCRATCH webrtc.ip_handling_policy set=%d\n", ok);
  }
}

void shim_secure_prefs_apply(cef_request_context_t* context) {
  for (int i = 0; i < SHIM_SECURE_PREF_COUNT; i++)
    set_bool_pref(context, g_secure_names[i], 0, &g_secure[i]);
}

static int read_result(pref_result_t* r, char* cause, int cause_len) {
  int status = __atomic_load_n(&r->status, __ATOMIC_ACQUIRE);
  int i = 0;
  if (cause != NULL && cause_len > 0) {
    for (; r->cause[i] != '\0' && i < cause_len - 1; i++) cause[i] = r->cause[i];
    cause[i] = '\0';
  }
  return status;
}

int shim_profile_reauth_status(char* cause, int cause_len) {
  return read_result(&g_reauth, cause, cause_len);
}

int shim_profile_download_bubble_status(char* cause, int cause_len) {
  return read_result(&g_download_bubble, cause, cause_len);
}

int shim_profile_download_check_status(char* cause, int cause_len) {
  return read_result(&g_download_check, cause, cause_len);
}

int shim_secure_pref_status(int index, char* cause, int cause_len) {
  if (index < 0 || index >= SHIM_SECURE_PREF_COUNT) return 0;
  return read_result(&g_secure[index], cause, cause_len);
}
