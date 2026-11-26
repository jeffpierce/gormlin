//go:build linux

#include "shim_internal.h"

static cef_request_context_t* g_content;
static cef_request_context_t* g_shell;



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

int shim_browser_context_kind(int handle) {
  shim_slot_t* slot = shim_slot_get(handle);
  if (!slot || slot->retiring || !slot->browser) return 0;
  return slot->context_kind;
}

void shim_contexts_stop(void) {
  shim_private_context_stop();
  shim_secure_context_stop();
  release_context(&g_shell);
  release_context(&g_content);
  shim_context_readiness_reset();
}

cef_request_context_t* shim_context_for_kind(int kind) {
  if (kind == SHIM_CONTEXT_CONTENT) return g_content;
  if (kind == SHIM_CONTEXT_SHELL) return g_shell;
  if (kind == SHIM_CONTEXT_SECURE) return shim_secure_context();
  if (kind == SHIM_CONTEXT_PRIVATE) return shim_private_context();
  return NULL;
}

int shim_context_readback(int handle, shim_context_readback_t* out) {
  cef_browser_t* browser = shim_table_get(handle);
  cef_browser_host_t* host;
  cef_request_context_t *actual, *expected;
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
