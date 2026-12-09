//go:build windows || darwin || linux

#include "shim_internal.h"

void shim_ax_retire(int handle) { (void)handle; }

enum { AX_TARGET_GONE = 1, AX_HOST_MISSING = 2 };

int shim_ax_enable_accessibility(int handle) {
  if (handle <= 0) return AX_TARGET_GONE;
  shim_slot_t* slot = shim_slot_get(handle);
  if (!slot || slot->retiring || !slot->browser ||
      !shim_kind_is_host_readable(slot->context_kind))
    return AX_TARGET_GONE;
  cef_browser_t* browser = slot->browser;
  cef_browser_host_t* host = browser->get_host(browser);
  if (!host) return AX_HOST_MISSING;
  slot = shim_slot_get(handle);
  if (!slot || slot->retiring || slot->browser != browser) {
    host->base.release(&host->base);
    return AX_TARGET_GONE;
  }
  host->set_accessibility_state(host, STATE_ENABLED);
  host->base.release(&host->base);
  return 0;
}
