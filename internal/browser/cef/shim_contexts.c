//go:build windows

#include "shim_internal.h"
#include "shim_extension_create.h"

/* Three explicit contexts: content and shell on different cache paths, and the
 * in-memory secure profile (shim_contexts_secure.c). Profile storage is
 * separate; CEF guarantees different request contexts never share a renderer
 * process (cef_request_context_capi.h). */
static cef_request_context_t* g_content = NULL;
static cef_request_context_t* g_shell = NULL;



static void release_context(cef_request_context_t** context) {
  if (*context == NULL) return;
  (*context)->base.base.release(&(*context)->base.base);
  *context = NULL;
}

int shim_contexts_start(const unsigned short* content_dir, int content_len,
                        const unsigned short* shell_dir, int shell_len) {
  cef_request_context_settings_t settings;
  int same, shares;
  shim_context_readiness_reset();
  if (content_dir == NULL || content_len <= 0 || shell_dir == NULL ||
      shell_len <= 0 || p_cef_request_context_create_context == NULL)
    return 0;
  memset(&settings, 0, sizeof(settings));
  settings.size = sizeof(settings);
  shim_set_str(&settings.cache_path, content_dir, content_len);
  g_content = shim_context_create_ready(&settings, 1);
  if (g_content == NULL) return 0;
  shim_set_str(&settings.cache_path, shell_dir, shell_len);
  g_shell = shim_context_create_ready(&settings, 2);
  if (g_shell == NULL) {
    shim_contexts_stop();
    return 0;
  }
  /* CEF's C API consumes one ref for each refptr_same argument. Keep the
   * stored context refs alive through these comparisons and later browsers. */
  g_shell->base.base.add_ref(&g_shell->base.base);
  same = g_content->is_same(g_content, g_shell);
  g_shell->base.base.add_ref(&g_shell->base.base);
  shares = g_content->is_sharing_with(g_content, g_shell);
  if (same || shares || !shim_secure_context_start()) {
    shim_contexts_stop();
    return 0;
  }
  return 1;
}

void shim_contexts_stop(void) {
  shim_secure_context_stop();
  release_context(&g_shell);
  release_context(&g_content);
  shim_context_readiness_reset();
}

cef_request_context_t* shim_context_for_kind(int kind) {
  if (kind == SHIM_CONTEXT_CONTENT) return g_content;
  if (kind == SHIM_CONTEXT_SHELL) return g_shell;
  if (kind == SHIM_CONTEXT_SECURE) return shim_secure_context();
  return NULL;
}

static int create_browser(void* parent_hwnd, int x, int y, int w, int h,
                          const unsigned short* url, int url_len, int kind, int start_hidden) {
  cef_request_context_t* context = shim_context_for_kind(kind);
  int handle;
  cef_window_info_t wi;
  cef_browser_settings_t bs;
  cef_string_t u;
  cef_client_t* client;
  cef_dictionary_value_t* extra;
  cef_browser_t* browser;
  shim_creation_begin();
  if (context == NULL) return shim_creation_fail("browser_context_unavailable");
  if (!p_cef_browser_host_create_browser_sync)
    return shim_creation_fail("cef_browser_create_api_unavailable");
  handle = shim_table_alloc();
  if (handle == 0) return 0;
  shim_slot_get(handle)->context_kind = kind;
  /* A secure page gets no WebMCP polyfill: nothing in it reaches Gormlin. */
  extra = shim_kind_is_host_readable(kind) || kind == SHIM_CONTEXT_SHELL
              ? shim_webmcp_extra_or_fail(kind, handle) : NULL;
  if (extra == NULL && kind != SHIM_CONTEXT_SECURE) return 0;
  shim_client_init();
  memset(&wi, 0, sizeof(wi));
  wi.size = sizeof(wi);
  /* Page browsers run in Chrome style, which is what lets extensions run; the
   * shell stays Alloy. */
  wi.runtime_style = shim_kind_is_page(kind) ? CEF_RUNTIME_STYLE_CHROME : CEF_RUNTIME_STYLE_ALLOY;
  wi.style = WS_CHILD | WS_VISIBLE | WS_CLIPCHILDREN | WS_CLIPSIBLINGS | WS_TABSTOP;
  if (start_hidden) wi.ex_style = WS_EX_NOACTIVATE;
  wi.parent_window = (cef_window_handle_t)parent_hwnd;
  wi.bounds.x = x;
  wi.bounds.y = y;
  wi.bounds.width = w;
  wi.bounds.height = h;
  memset(&bs, 0, sizeof(bs));
  bs.size = sizeof(bs);
  /* Web content gets the web default white canvas; the dark profile scheme
   * painted pages without a CSS background dark gray (fh50-17). */
  if (shim_kind_is_page(kind)) bs.background_color = 0xFFFFFFFF;
  if (shim_kind_is_page(kind)) shim_page_no_zoom_bubble(&bs);
  shim_set_str(&u, url, url_len);
  /* CEF consumes one call ref; keep our permanent references alive. */
  client = shim_lifecycle_client_for(shim_client(),handle,kind);
  if(!client){if(extra)extra->base.release(&extra->base);shim_table_free(handle);return 0;}
  context->base.base.add_ref(&context->base.base);
  int previous_pending = g_pending_handle;
  g_pending_handle = handle;
  browser = p_cef_browser_host_create_browser_sync(
      &wi, client, &u, &bs, extra, context);
  g_pending_handle = previous_pending;
  if (browser == NULL) {
    shim_table_free(handle);
    return shim_creation_fail("cef_native_browser_creation_failed");
  }
  shim_slot_t* slot = shim_slot_get(handle);
  if (!slot || slot->retiring) {
    browser->base.release(&browser->base);
    return shim_creation_fail("browser_retired_during_creation");
  }
  if (slot->browser == NULL) {
    slot->browser = browser;
    slot->browser_id = browser->get_identifier(browser);
  } else {
    browser->base.release(&browser->base);
  }
  return handle;
}

int shim_create_browser(void* parent_hwnd, int x, int y, int w, int h,
                        const unsigned short* url, int url_len) {
  return create_browser(parent_hwnd, x, y, w, h, url, url_len, SHIM_CONTEXT_CONTENT, 0);
}

int shim_create_extension_page(void* parent) {
  int handle = create_browser(parent, 0, 0, 1, 1, NULL, 0, SHIM_CONTEXT_CONTENT, 1);
  if (!handle) return 0;
  HWND hwnd = (HWND)(ULONG_PTR)shim_get_hwnd(handle);
  if (!hwnd || !(GetWindowLongPtrW(hwnd, GWL_STYLE) & WS_CHILD) ||
      GetAncestor(hwnd, GA_PARENT) != parent) {
    if (hwnd) ShowWindow(hwnd, SW_HIDE);
    shim_close(handle);
    return shim_creation_fail("extension_window_not_a_shell_child");
  }
  shim_show(handle, 0);
  return handle;
}

int shim_create_secure_browser(void* parent_hwnd, int x, int y, int w, int h,
                               const unsigned short* url, int url_len) {
  return create_browser(parent_hwnd, x, y, w, h, url, url_len, SHIM_CONTEXT_SECURE, 0);
}

int shim_create_shell_browser(void* parent_hwnd, int x, int y, int w, int h,
                              const unsigned short* url, int url_len) {
  return create_browser(parent_hwnd, x, y, w, h, url, url_len, SHIM_CONTEXT_SHELL, 0);
}

int shim_context_readback(int handle, shim_context_readback_t* out) {
  cef_browser_t* browser = shim_table_get(handle);
  cef_browser_host_t* host;
  cef_request_context_t* actual;
  cef_request_context_t* expected;
  cef_string_userfree_t path;
  int kind;
  if (out == NULL || browser == NULL) return 0;
  memset(out, 0, sizeof(*out));
  kind = shim_slot_get(handle)->context_kind;
  expected = shim_context_for_kind(kind);
  if (expected == NULL) return 0;
  host = browser->get_host(browser);
  if (host == NULL) return 0;
  actual = host->get_request_context(host);
  if (actual == NULL) {
    host->base.release(&host->base);
    return 0;
  }
  out->kind = kind;
  expected->base.base.add_ref(&expected->base.base);
  out->same_expected = actual->is_same(actual, expected);
  out->shares_other_storage = shim_context_shares_other(actual, kind);
  path = actual->get_cache_path(actual);
  if (path != NULL && path->str != NULL && path->length < 1024) {
    out->cache_len = (int)path->length;
    memcpy(out->cache_path, path->str, path->length * sizeof(unsigned short));
  }
  if (path != NULL) p_cef_string_userfree_utf16_free((void*)path);
  actual->base.base.release(&actual->base.base);
  host->base.release(&host->base);
  return 1;
}
