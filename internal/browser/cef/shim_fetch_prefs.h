#ifndef CEF_SHIM_FETCH_PREFS_H
#define CEF_SHIM_FETCH_PREFS_H

/* What a windowless browser's private request context is told before the
 * browser's first request (shim_fetch_prefs.c). UI thread; 0 on failure. */
int shim_fetch_set_language(int handle, const unsigned short* language, int len);
/* Every connection of the context goes to the SOCKS5 listener on this loopback
 * port, or nowhere, and none is opened ahead of need. */
int shim_fetch_set_proxy(int handle, int port);

#ifdef CEF_SHIM_INTERNAL_H
/* Values for the "proxy" preference; NULL when CEF made none. */
cef_value_t* shim_proxy_mode_value(const char* mode);
cef_value_t* shim_proxy_socks_value(int port);
/* A web_fetch browser starts on about:blank. Those load events are not the
 * fetch's. */
int shim_fetch_placeholder_url(int handle, const cef_string_t* url);
int shim_fetch_frame_is_placeholder(int handle, cef_frame_t* frame);
#endif
#endif
