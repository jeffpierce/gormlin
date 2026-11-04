//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_secure.h"

/* The secure reach gate at the main-frame navigation decision (on_before_browse,
 * UI thread). A secure tab, or a popup frame a secure tab owns, asks Go
 * (secure_events.go) whether its origin is in reach; Go writes the receipt and
 * shows the block page. Every other kind passes untouched. */
int shim_secure_navigation_refused(int handle, int browser_id,
                                   const unsigned short* url, int url_len,
                                   int truncated) {
  int popup = handle == 0;
  int owner = popup ? shim_popup_opener_handle(browser_id) : handle;
  shim_slot_t* slot = owner != 0 ? shim_slot_get(owner) : NULL;
  if (slot == NULL || slot->context_kind != SHIM_CONTEXT_SECURE) return 0;
  return !goCefSecureNavigationAllowed(owner, popup, (unsigned short*)url, url_len, truncated);
}

int shim_secure_browser(cef_browser_t* browser) {
  int id, handle;
  shim_slot_t* slot;
  if (browser == NULL || browser->get_identifier == NULL) return 0;
  id = browser->get_identifier(browser);
  handle = shim_table_find_by_browser_id(id);
  if (handle == 0) handle = shim_popup_opener_handle(id);
  slot = handle != 0 ? shim_slot_get(handle) : NULL;
  return slot != NULL && slot->context_kind == SHIM_CONTEXT_SECURE ? handle : 0;
}
