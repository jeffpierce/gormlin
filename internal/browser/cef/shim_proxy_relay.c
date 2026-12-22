//go:build windows || darwin || linux

/* While an agent under site rules drives a visible tab, that tab's profile
 * sends its connections through the host's own SOCKS5 relay
 * (cmd/gormlin/browser_site_relay.go). The preference is the profile's, so the
 * person's tabs use the relay too, and it goes back when the driving ends. */
#include "shim_internal.h"
#include "shim_slot_state.h"
#include "shim_fetch_prefs.h"
#include "shim_proxy_relay.h"
#include "include/capi/cef_urlrequest_capi.h"
#include <stdio.h>

cef_request_t* (*p_cef_request_create)(void);
cef_urlrequest_t* (*p_cef_urlrequest_create)(cef_request_t*, struct _cef_urlrequest_client_t*,
                                             cef_request_context_t*);
static int stale_cleared;

static void ascii(cef_string_t* out, unsigned short* wide, int cap, const char* text) {
  int n = 0;
  for (; text[n] != 0 && n < cap; n++) wide[n] = (unsigned char)text[n];
  shim_set_str(out, wide, n);
}

static int equals(const cef_string_userfree_t s, const char* text, int prefix) {
  size_t n = strlen(text);
  if (s == NULL || s->str == NULL || (prefix ? s->length < n : s->length != n)) return 0;
  for (size_t i = 0; i < n; i++)
    if (s->str[i] != (unsigned char)text[i]) return 0;
  return 1;
}

static int field(cef_dictionary_value_t* dict, const char* key, const char* text, int prefix) {
  unsigned short wide[32];
  cef_string_t k;
  ascii(&k, wide, 32, key);
  cef_string_userfree_t s = dict->get_string(dict, &k);
  int same = equals(s, text, prefix);
  if (s != NULL) p_cef_string_userfree_utf16_free((void*)s);
  return same;
}

/* The profile's proxy preference as it is in force. */
static int proxy_mode(cef_request_context_t* context) {
  unsigned short wide[8];
  cef_string_t key;
  int mode = SHIM_PROXY_CONFIGURED;
  ascii(&key, wide, 8, "proxy");
  cef_value_t* value = context->base.get_preference(&context->base, &key);
  if (value == NULL) return SHIM_PROXY_UNREADABLE;
  cef_dictionary_value_t* dict = value->get_dictionary(value);
  if (dict == NULL) {
    mode = SHIM_PROXY_UNREADABLE;
  } else {
    if (field(dict, "mode", "system", 0)) mode = SHIM_PROXY_SYSTEM;
    else if (field(dict, "mode", "direct", 0)) mode = SHIM_PROXY_DIRECT;
    else if (field(dict, "server", "socks5://127.0.0.1:", 1) &&
             field(dict, "bypass_list", "<-loopback>", 0)) mode = SHIM_PROXY_RELAY;
    dict->base.release(&dict->base);
  }
  value->base.release(&value->base);
  return mode;
}

int shim_proxy_mode(int kind) {
  cef_request_context_t* context = shim_context_for_kind(kind);
  return context != NULL ? proxy_mode(context) : SHIM_PROXY_UNREADABLE;
}

/* Sets "proxy" to value, or with NULL to Chromium's default, the system's. */
static int set_proxy(cef_request_context_t* context, cef_value_t* value) {
  unsigned short wide[8];
  cef_string_t key, error;
  ascii(&key, wide, 8, "proxy");
  memset(&error, 0, sizeof(error));
  int ok = context->base.set_preference(&context->base, &key, value, &error);
  if (error.dtor != NULL) error.dtor(error.str);
  return ok;
}

int shim_proxy_relay(int kind, int port) {
  cef_request_context_t* context = shim_context_for_kind(kind);
  cef_value_t* value = shim_proxy_socks_value(port);
  if (context == NULL || value == NULL) {
    if (value != NULL) value->base.release(&value->base);
    return 0;
  }
  return set_proxy(context, value);
}

int shim_proxy_restore(int kind, int mode) {
  cef_request_context_t* context = shim_context_for_kind(kind);
  if (context == NULL) return 1; /* the profile, and its preference, are gone */
  return set_proxy(context, mode == SHIM_PROXY_SYSTEM ? NULL : shim_proxy_mode_value("direct"));
}

/* The preference is written to disk. After a crash it names a relay that is
 * gone, and nothing would load. */
void shim_proxy_clear_stale(cef_request_context_t* context) {
  if (proxy_mode(context) == SHIM_PROXY_RELAY)
    __atomic_store_n(&stale_cleared, set_proxy(context, NULL) ? 1 : 2, __ATOMIC_RELEASE);
}
int shim_proxy_stale_cleared(void) { return __atomic_load_n(&stale_cleared, __ATOMIC_ACQUIRE); }

/* --- the request that shows which way the profile's connections go --- */

static void release_request(cef_urlrequest_t* request) {
  if (request != NULL) request->base.release(&request->base);
}
static void CEF_CALLBACK probe_complete(cef_urlrequest_client_t* self, cef_urlrequest_t* request) {
  (void)self;
  release_request(request);
}
static void CEF_CALLBACK probe_progress(cef_urlrequest_client_t* self, cef_urlrequest_t* request,
                                        int64_t current, int64_t total) {
  (void)self; (void)current; (void)total;
  release_request(request);
}
static void CEF_CALLBACK probe_data(cef_urlrequest_client_t* self, cef_urlrequest_t* request,
                                    const void* data, size_t length) {
  (void)self; (void)data; (void)length;
  release_request(request);
}
static int CEF_CALLBACK probe_credentials(cef_urlrequest_client_t* self, int proxy,
    const cef_string_t* host, int port, const cef_string_t* realm,
    const cef_string_t* scheme, cef_auth_callback_t* callback) {
  (void)self; (void)proxy; (void)host; (void)port; (void)realm; (void)scheme;
  if (callback != NULL) callback->base.release(&callback->base);
  return 0;
}

int shim_proxy_probe(int kind, int port, const char* nonce) {
  cef_request_context_t* context = shim_context_for_kind(kind);
  char url[128];
  unsigned short wide[128];
  cef_string_t text;
  if (context == NULL) return -1;
  if (p_cef_request_create == NULL || p_cef_urlrequest_create == NULL) return 0;
  cef_request_t* request = p_cef_request_create();
  cef_urlrequest_client_t* client =
      (cef_urlrequest_client_t*)shim_rc_new(sizeof(cef_urlrequest_client_t));
  if (request == NULL || client == NULL) {
    if (request != NULL) request->base.release(&request->base);
    if (client != NULL) client->base.release(&client->base);
    return 0;
  }
  client->on_request_complete = probe_complete;
  client->on_upload_progress = probe_progress;
  client->on_download_progress = probe_progress;
  client->on_download_data = probe_data;
  client->get_auth_credentials = probe_credentials;
  snprintf(url, sizeof(url), "http://127.0.0.1:%d/%s", port, nonce);
  ascii(&text, wide, 128, url);
  request->set_url(request, &text);
  request->set_flags(request, UR_FLAG_SKIP_CACHE | UR_FLAG_DISABLE_CACHE | UR_FLAG_STOP_ON_REDIRECT);
  /* CEF consumes one reference of each argument. */
  context->base.base.add_ref(&context->base.base);
  cef_urlrequest_t* sent = p_cef_urlrequest_create(request, client, context);
  release_request(sent); /* it runs on without the caller's reference */
  return sent != NULL;
}