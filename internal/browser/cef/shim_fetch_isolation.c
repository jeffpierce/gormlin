//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_fetch.h"

/* The browser's actual context must be neither the content nor the shell
 * profile, must not share storage with them, and must be in memory. */
int shim_fetch_context_isolated(cef_browser_t* browser) {
  cef_browser_host_t* host = browser->get_host(browser);
  cef_request_context_t* actual;
  cef_string_userfree_t path;
  int isolated = 0, k;
  if (host == NULL) return 0;
  actual = host->get_request_context(host);
  if (actual != NULL) {
    isolated = 1;
    for (k = 1; k <= 2; k++) {
      cef_request_context_t* other = shim_context_for_kind(k);
      if (other == NULL) {
        isolated = 0;
        break;
      }
      /* is_same / is_sharing_with each consume one reference. */
      other->base.base.add_ref(&other->base.base);
      if (actual->is_same(actual, other)) isolated = 0;
      other->base.base.add_ref(&other->base.base);
      if (actual->is_sharing_with(actual, other)) isolated = 0;
    }
    path = actual->get_cache_path(actual);
    if (path != NULL) {
      if (path->length != 0) isolated = 0;
      p_cef_string_userfree_utf16_free((void*)path);
    }
    actual->base.base.release(&actual->base.base);
  }
  host->base.release(&host->base);
  return isolated;
}

