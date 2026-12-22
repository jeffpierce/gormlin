//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_slot_state.h"
#include "shim_fetch_prefs.h"
#include <stdio.h>

/* Chromium builds Accept-Language from the request context's
 * intl.accept_languages preference and overrides a header set on the request.
 * Setting the preference before the context was ready, or racing the first
 * request, left pages seeing en-US (CEF 158, the TestFetchBrowserAcceptLanguage
 * witness). So a web_fetch browser is created on about:blank, the host sets its
 * preferences, and only then loads the URL. */
#define FETCH_LANGUAGE_MAX_UNITS 256

static int set_pref(int handle, const char* name, cef_value_t* value) {
  cef_browser_t* browser = shim_table_get(handle);
  cef_browser_host_t* host = browser != NULL && value != NULL ? browser->get_host(browser) : NULL;
  cef_request_context_t* context = host != NULL ? host->get_request_context(host) : NULL;
  unsigned short wide[64];
  cef_string_t key, error;
  int n = 0, ok = 0;
  if (host != NULL) host->base.release(&host->base);
  if (context == NULL) {
    if (value != NULL) value->base.release(&value->base);
    return 0;
  }
  for (; name[n] != 0 && n < 64; n++) wide[n] = (unsigned char)name[n];
  shim_set_str(&key, wide, n);
  memset(&error, 0, sizeof(error));
  /* set_preference consumes value's only reference (see shim_profile_prefs.c). */
  ok = context->base.set_preference(&context->base, &key, value, &error);
  if (error.dtor != NULL) error.dtor(error.str);
  context->base.base.release(&context->base.base);
  return ok;
}

/* intl.accept_languages is a plain comma list (Chromium adds the q values),
 * so the q parts of the caller's Accept-Language value are dropped and the
 * language order is kept. */
int shim_fetch_set_language(int handle, const unsigned short* language, int language_len) {
  unsigned short list[FETCH_LANGUAGE_MAX_UNITS];
  int n = 0, skipping = 0;
  cef_string_t text;
  cef_value_t* value;
  if (language_len > FETCH_LANGUAGE_MAX_UNITS) language_len = FETCH_LANGUAGE_MAX_UNITS;
  for (int i = 0; i < language_len; i++) {
    unsigned short c = language[i];
    if (c == ';') { skipping = 1; continue; }
    if (c == ',') { skipping = 0; if (n > 0 && list[n - 1] != ',') list[n++] = ','; continue; }
    if (skipping || c == ' ') continue;
    list[n++] = c;
  }
  while (n > 0 && list[n - 1] == ',') n--;
  if (n == 0 || p_cef_value_create == NULL || (value = p_cef_value_create()) == NULL) return 0;
  shim_set_str(&text, list, n);
  value->set_string(value, &text);
  return set_pref(handle, "intl.accept_languages", value);
}

static void put(cef_dictionary_value_t* dict, const char* key, const char* text) {
  unsigned short wide_key[32], wide_text[64];
  cef_string_t k, t;
  int i = 0, j = 0;
  for (; key[i] != 0; i++) wide_key[i] = (unsigned char)key[i];
  for (; text[j] != 0; j++) wide_text[j] = (unsigned char)text[j];
  shim_set_str(&k, wide_key, i);
  shim_set_str(&t, wide_text, j);
  dict->set_string(dict, &k, &t);
}

int shim_fetch_set_proxy(int handle, int port) {
  char server[64];
  cef_dictionary_value_t* proxy;
  cef_value_t *value, *never;
  if (p_cef_value_create == NULL || p_cef_dictionary_value_create == NULL) return 0;
  value = p_cef_value_create();
  never = p_cef_value_create();
  proxy = p_cef_dictionary_value_create();
  snprintf(server, sizeof(server), "socks5://127.0.0.1:%d", port);
  if (proxy != NULL && value != NULL) {
    put(proxy, "mode", "fixed_servers");
    put(proxy, "server", server);
    put(proxy, "bypass_list", "<-loopback>"); /* loopback is not left out */
    value->set_dictionary(value, proxy); /* consumes proxy */
  }
  if (never != NULL) never->set_int(never, 2); /* prefetch::NetworkPredictionOptions::kDisabled */
  int quiet = set_pref(handle, "net.network_prediction_options", never);
  return set_pref(handle, "proxy", value) && proxy != NULL && quiet;
}

int shim_fetch_placeholder_url(int handle, const cef_string_t* url) {
  static const unsigned short blank[] = {'a', 'b', 'o', 'u', 't', ':', 'b', 'l', 'a', 'n', 'k'};
  shim_slot_t* slot = shim_slot_get(handle);
  return slot != NULL && slot->context_kind == SHIM_CONTEXT_FETCH && url != NULL && url->str != NULL &&
         url->length == sizeof(blank) / sizeof(blank[0]) && memcmp(url->str, blank, sizeof(blank)) == 0;
}

int shim_fetch_frame_is_placeholder(int handle, cef_frame_t* frame) {
  cef_string_userfree_t url = frame != NULL ? frame->get_url(frame) : NULL;
  int placeholder = shim_fetch_placeholder_url(handle, url);
  if (url != NULL) p_cef_string_userfree_utf16_free((void*)url);
  return placeholder;
}
