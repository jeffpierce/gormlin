//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_home.h"

/* The secure-tab profile: a request context with an empty cache_path, which
 * CEF backs with a unique in-memory (off-the-record) profile. Nothing it holds
 * reaches disk; its persistent cookies leave only through the sealed jar
 * (shim_secure_cookies.c). Created right after content and shell on the CEF UI
 * thread, replaced when a secure session ends (shim_secure_context_renew), and
 * owned until shim_contexts_stop. */
extern int shim_profile_start(void);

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
  if (!shim_profile_start()) return 0;
  cef_request_context_t* g_secure = shim_secure_context();
  if (g_secure == NULL) return 0;
  for (kind = SHIM_CONTEXT_CONTENT; kind <= SHIM_CONTEXT_SHELL; kind++) {
    if (!compare(g_secure, shim_context_for_kind(kind), &same, &shares) || same || shares) {
      shim_secure_context_stop();
      return 0;
    }
  }
  return 1;
}

/* Compatibility call never replaces a live or merely transferred generation. */
int shim_secure_context_renew(void) {
  uint64_t generation=shim_lifecycle_secure_generation();
  if(generation && shim_profile_state(shim_lifecycle_epoch,generation)!=3)return 0;
  return shim_secure_context_start() && shim_home_secure_register();
}
int shim_context_shares_other(cef_request_context_t* actual, int kind) {
  static const int kinds[] = {SHIM_CONTEXT_CONTENT, SHIM_CONTEXT_SHELL, SHIM_CONTEXT_SECURE, SHIM_CONTEXT_PRIVATE};
  int same, shares;
  for (size_t i = 0; i < sizeof(kinds) / sizeof(kinds[0]); i++) {
    if (kinds[i] == kind) continue;
    same = shares = 0;
    cef_request_context_t* other = shim_context_for_kind(kinds[i]);
    /* A context that does not exist cannot share storage. The secure one is
     * NULL after a secure tab closes until the next secure tab starts a new
     * profile (gormlin_bugs:402); counting that gap as sharing refused every
     * new tab and fetch browser. Content and shell stay fail-closed. */
    if (!other && (kinds[i] == SHIM_CONTEXT_PRIVATE || kinds[i] == SHIM_CONTEXT_SECURE)) continue;
    if (!compare(actual, other, &same, &shares)) return 1;
    if (same || shares) return 1;
  }
  return 0;
}
