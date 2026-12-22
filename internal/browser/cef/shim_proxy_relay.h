#ifndef GORMLIN_SHIM_PROXY_RELAY_H
#define GORMLIN_SHIM_PROXY_RELAY_H

enum {
  SHIM_PROXY_UNREADABLE, SHIM_PROXY_SYSTEM, SHIM_PROXY_DIRECT,
  SHIM_PROXY_RELAY,      /* one of this host's relays */
  SHIM_PROXY_CONFIGURED  /* a proxy somebody chose */
};

/* UI thread. kind is the profile (shim_context_kind.h). */
int shim_proxy_mode(int kind);
int shim_proxy_relay(int kind, int port);
int shim_proxy_restore(int kind, int mode); /* mode is what shim_proxy_mode said before */
/* Asks for http://127.0.0.1:<port>/<nonce> from the profile. The relay on that
 * port sees whether it came as SOCKS or straight. 1 sent, 0 not, -1 when the
 * profile is gone. */
int shim_proxy_probe(int kind, int port, const char* nonce);
int shim_proxy_stale_cleared(void); /* 0 none found, 1 cleared, 2 still there */

#ifdef CEF_SHIM_INTERNAL_H
#include "include/capi/cef_urlrequest_capi.h"
extern cef_request_t* (*p_cef_request_create)(void);
extern cef_urlrequest_t* (*p_cef_urlrequest_create)(cef_request_t*, struct _cef_urlrequest_client_t*,
                                                    cef_request_context_t*);
void shim_proxy_clear_stale(cef_request_context_t* context);
#endif
#endif