#ifndef CEF_SHIM_WEBMCP_GO_H
#define CEF_SHIM_WEBMCP_GO_H

/* What Go (webmcp.go) calls. Plain types only, so cgo needs no CEF headers. */

/* Stores the polyfill (UTF-16, up to 1 MiB) that new page browsers carry in
 * extra_info. Returns 1 on success. Call before the first browser exists. */
int shim_webmcp_set_script(const unsigned short* script, int length);

/* Returns the handle of a live browser id, or 0. */
int shim_webmcp_handle_for_browser(int browser_id);

/* Sends one host body to the polyfill of exactly (renderer, context) in the
 * handle's main frame. 0 accepted, 1 unavailable, 2 stale (browser id differs),
 * 3 invalid. Runs on the CEF UI thread. */
int shim_webmcp_post(int handle, int expected_browser_id,
                     const unsigned short* renderer, int renderer_len,
                     const unsigned short* context, int context_len,
                     const unsigned short* call_id, int call_len,
                     const unsigned short* body, int body_len);

#endif
