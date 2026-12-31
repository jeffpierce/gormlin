#ifndef CEF_SHIM_WEBMCP_H
#define CEF_SHIM_WEBMCP_H

/* WebMCP native channel (leaf A). Included from shim_internal.h, so every shim
 * .c file sees it. Wire: internal/seam/webmcp_page.go. C never parses a body;
 * it enforces the per-type size caps, attaches the native identity, and moves
 * strings between the polyfill and Go.
 *
 * Process messages (version in the name):
 *   renderer -> browser  gormlin.webmcp.in.v1            [renderer, context, type, body]
 *   browser  -> renderer gormlin.webmcp.out.v1           [renderer, context, call_id, body]
 *   renderer -> browser  gormlin.webmcp.undeliverable.v1 [renderer, context, call_id, cause]
 *   renderer -> browser  gormlin.webmcp.native.v1        [renderer, context, event, cause, detail]
 * The last one carries install/skip/failure/refusal receipts for the log. */

/* Value of "gormlin_kind" in a browser's extra_info. A browser created
 * without extra_info (web_fetch, popups) has neither the shell bootstrap nor
 * the polyfill. */
#define WEBMCP_KIND_PAGE 1
#define WEBMCP_KIND_SHELL 2
#define WEBMCP_KIND_AGENT 3 /* an agent's own invisible browser: no WebMCP, only the click observer */

#define WEBMCP_CAP_SMALL (4 * 1024)
#define WEBMCP_CAP_TOOLS (512 * 1024)
#define WEBMCP_CAP_RESULT (160 * 1024)
#define WEBMCP_CAP_HOST_BODY (128 * 1024)
#define WEBMCP_CAP_SCRIPT (1024 * 1024)
#define WEBMCP_CAP_URL (64 * 1024)
#define WEBMCP_TOKEN_CAP 128
#define WEBMCP_CALL_CAP 64
#define WEBMCP_CONTEXT_SLOTS 64
#define WEBMCP_BROWSER_SLOTS 64

/* native.v1 events */
#define WEBMCP_NATIVE_INSTALLED 1
#define WEBMCP_NATIVE_SKIPPED 2
#define WEBMCP_NATIVE_FAILED 3
#define WEBMCP_NATIVE_REFUSED 4

/* undeliverable.v1 causes */
#define WEBMCP_UNDELIVERABLE_STALE 1
#define WEBMCP_UNDELIVERABLE_NOT_INSTALLED 2

/* Browser-process drops, reported to Go */
#define WEBMCP_DROP_NOT_PAGE_BROWSER 1
#define WEBMCP_DROP_NOT_MAIN_FRAME 2
#define WEBMCP_DROP_MALFORMED 3
#define WEBMCP_DROP_BAD_TYPE 4
#define WEBMCP_DROP_OVERSIZE 5
#define WEBMCP_DROP_NO_FRAME_IDENTITY 6
#define WEBMCP_DROP_URL_TOO_LONG 7

extern cef_dictionary_value_t* (*p_cef_dictionary_value_create)(void);

/* shim_webmcp_common.c */
int shim_webmcp_type_cap(const unsigned short* type, int length); /* -1: unknown */
int shim_webmcp_ascii_equals(const unsigned short* text, int length, const char* ascii);
cef_dictionary_value_t* shim_webmcp_extra_info(int kind); /* NULL: unavailable */
cef_dictionary_value_t* shim_webmcp_extra_or_fail(int kind, int handle); /* frees handle and records the cause on NULL */

/* shim_webmcp_render.c (renderer process) */
void CEF_CALLBACK shim_webmcp_on_browser_created(
    cef_render_process_handler_t* self, cef_browser_t* browser,
    cef_dictionary_value_t* extra_info);
void CEF_CALLBACK shim_webmcp_on_browser_destroyed(
    cef_render_process_handler_t* self, cef_browser_t* browser);
int shim_webmcp_browser_kind(cef_browser_t* browser); /* 0: no extra_info */
void shim_webmcp_render_created(cef_browser_t* browser, cef_frame_t* frame,
    cef_v8context_t* context, const unsigned short* context_id, int context_len);
void shim_webmcp_render_released(cef_browser_t* browser, cef_v8context_t* context);
void shim_webmcp_notify(cef_frame_t* frame, const unsigned short* context_id,
    int context_len, int event, const char* cause, const unsigned short* detail,
    int detail_len);

/* shim_webmcp_render_msg.c (renderer process): returns 1 when handled */
int shim_webmcp_render_message(cef_browser_t* browser, cef_frame_t* frame,
    cef_process_id_t source, cef_process_message_t* message);

/* shim_webmcp_browser.c (browser process): returns 1 when handled */
int shim_webmcp_browser_message(cef_browser_t* browser, cef_frame_t* frame,
    cef_process_id_t source, cef_process_message_t* message);

#endif
