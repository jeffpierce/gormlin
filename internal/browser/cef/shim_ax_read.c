//go:build windows || darwin || linux

#include "shim_internal.h"

void shim_ax_retire(int handle) { (void)handle; }

enum { AX_TARGET_GONE = 1, AX_HOST_MISSING = 2, AX_CONTEXT_NOT_HOST_READABLE = 3, AX_INVALID_STATE = 4 };

int shim_ax_set_accessibility_state(int handle, int state) {
  if (handle <= 0) return AX_TARGET_GONE;
  if (state != STATE_DEFAULT && state != STATE_ENABLED && state != STATE_DISABLED) return AX_INVALID_STATE;
  shim_slot_t* slot = shim_slot_get(handle);
  if (!slot || slot->retiring || !slot->browser)
    return AX_TARGET_GONE;
  if (!shim_kind_is_host_readable(slot->context_kind))
    return AX_CONTEXT_NOT_HOST_READABLE;
  cef_browser_t* browser = slot->browser;
  cef_browser_host_t* host = browser->get_host(browser);
  if (!host) return AX_HOST_MISSING;
  slot = shim_slot_get(handle);
  if (!slot || slot->retiring || slot->browser != browser) {
    host->base.release(&host->base);
    return AX_TARGET_GONE;
  }
  host->set_accessibility_state(host, (cef_state_t)state);
  host->base.release(&host->base);
  return 0;
}

int shim_ax_enable_accessibility(int handle) {
  return shim_ax_set_accessibility_state(handle, STATE_ENABLED);
}
