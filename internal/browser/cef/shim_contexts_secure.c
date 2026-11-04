//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_home.h"

/* The secure-tab profile: a request context with an empty cache_path, which
 * CEF backs with a unique in-memory (off-the-record) profile. Nothing it holds
 * reaches disk; its persistent cookies leave only through the sealed jar
 * (shim_secure_cookies.c). Created right after content and shell on the CEF UI
 * thread, replaced when a secure session ends (shim_secure_context_renew), and
 * owned until shim_contexts_stop. */
static cef_request_context_t* g_secure;

static int compare(cef_request_context_t* actual, cef_request_context_t* other,
                   int* same, int* shares) {
  if (actual == NULL || other == NULL) return 0;
  /* is_same / is_sharing_with each consume one reference of their argument. */
  other->base.base.add_ref(&other->base.base);
  *same = actual->is_same(actual, other);
  other->base.base.add_ref(&other->base.base);
  *shares = actual->is_sharing_with(actual, other);
  return 1;
}

int shim_secure_context_start(void) {
  cef_request_context_settings_t settings;
  int same = 0, shares = 0, kind;
  memset(&settings, 0, sizeof(settings));
  settings.size = sizeof(settings); /* cache_path left empty: in memory */
  g_secure = shim_context_create_ready(&settings, SHIM_CONTEXT_SECURE);
  if (g_secure == NULL) return 0;
  for (kind = SHIM_CONTEXT_CONTENT; kind <= SHIM_CONTEXT_SHELL; kind++) {
    if (!compare(g_secure, shim_context_for_kind(kind), &same, &shares) || same || shares) {
      shim_secure_context_stop();
      return 0;
    }
  }
  return 1;
}

void shim_secure_context_stop(void) {
  if (g_secure == NULL) return;
  g_secure->base.base.release(&g_secure->base.base);
  g_secure = NULL;
}

cef_request_context_t* shim_secure_context(void) { return g_secure; }

/* Ends a secure session's profile. The in-memory context is released and a new
 * one, which CEF backs with a new unique off-the-record profile, takes its
 * place, so nothing the last session held (cookies, storage, caches, service
 * workers) is visible to the next. The caller guarantees no secure tab is open;
 * a secure popup still open keeps the old profile alive until it closes.
 * Returns 1 when the new context exists and serves Home; its initialization
 * arrives on the secure readiness bit. 0 leaves no secure context, so secure
 * tab creation fails with a cause. CEF UI thread only. */
int shim_secure_context_renew(void) {
  shim_home_secure_unregister();
  shim_secure_context_stop();
  shim_context_readiness_clear(SHIM_CONTEXT_SECURE);
  if (!shim_secure_context_start()) return 0;
  return shim_home_secure_register();
}

int shim_context_shares_other(cef_request_context_t* actual, int kind) {
  static const int kinds[] = {SHIM_CONTEXT_CONTENT, SHIM_CONTEXT_SHELL, SHIM_CONTEXT_SECURE};
  int same, shares;
  for (size_t i = 0; i < sizeof(kinds) / sizeof(kinds[0]); i++) {
    if (kinds[i] == kind) continue;
    same = shares = 0;
    if (!compare(actual, shim_context_for_kind(kinds[i]), &same, &shares)) return 1;
    if (same || shares) return 1;
  }
  return 0;
}
