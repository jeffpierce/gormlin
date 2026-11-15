//go:build windows || darwin || linux
#include "shim_internal.h"

int shim_popup_identity(int browser_id, uint64_t* epoch, uint64_t* key,
    uint64_t* profile, int* kind) {
  shim_lifecycle_browser_t* e;
  *epoch = *key = *profile = 0;
  *kind = 0;
  for (e = shim_lifecycle_browsers; e; e = e->next)
    if (e->created && !e->retired && e->browser_id == browser_id) break;
  if (!e || !e->browser) return 0;
  /* Identity is retained even if the context proof fails: it still names the
   * owner that must be reconciled, but conveys no ordinary-content authority. */
  *epoch = e->epoch; *key = e->token;
  cef_browser_host_t* host = e->browser->get_host(e->browser);
  if (!host) return 0;
  cef_request_context_t* actual = host->get_request_context(host);
  host->base.release(&host->base);
  cef_request_context_t* expected = shim_context_for_kind(e->kind);
  if (!actual || !expected) {
    if (actual) actual->base.base.release(&actual->base.base);
    return 0;
  }
  expected->base.base.add_ref(&expected->base.base);
  int same = actual->is_same(actual, expected);
  int shares = shim_context_shares_other(actual, e->kind);
  actual->base.base.release(&actual->base.base);
  if (!same || shares || !shim_kind_is_page(e->kind) ||
      (e->kind == SHIM_CONTEXT_SECURE && !e->profile)) return 0;
  *kind = e->kind; *profile = e->profile;
  return 1;
}
