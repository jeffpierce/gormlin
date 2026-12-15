#ifndef CEF_SHIM_WEBMCP_RENDER_PRIVATE_H
#define CEF_SHIM_WEBMCP_RENDER_PRIVATE_H

/* Renderer-process tables shared by shim_webmcp_render*.c and
 * shim_webmcp_install.c. Both are bounded (WEBMCP_*_SLOTS). */

typedef struct {
  unsigned int refs; /* live browser objects sharing this ID during replacement */
  int browser_id;
  int kind;
  int script_len;
  unsigned short* script; /* owned copy, page browsers only */
} wm_browser_t;

typedef struct {
  int used;
  int browser_id;
  int context_len;
  int refused; /* native.v1 refusal receipts sent for this context */
  unsigned short context_id[WEBMCP_TOKEN_CAP];
  cef_v8context_t* context; /* owned reference */
  cef_v8value_t* deliver;   /* owned reference to the polyfill's deliver */
} wm_context_t;

extern wm_context_t g_wm_contexts[WEBMCP_CONTEXT_SLOTS];
wm_context_t* shim_webmcp_find_context(cef_v8context_t* context);
cef_v8handler_t* shim_webmcp_post_handler(void);
wm_browser_t* shim_webmcp_browser_entry(int browser_id, int* overflowed);

#endif
