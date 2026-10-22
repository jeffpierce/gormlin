//go:build windows || darwin || linux

#include "shim_internal.h"
#include <limits.h>
#include <math.h>

static cef_browser_host_t* zoom_host(int handle) {
  cef_browser_t* browser = shim_table_get(handle);
  return browser ? browser->get_host(browser) : NULL;
}

static int zoom_read(int handle, cef_browser_host_t* host, shim_zoom_state_t* out) {
  double level = host->get_zoom_level(host);
  double default_level = host->get_default_zoom_level(host);
  if (!isfinite(level) || !isfinite(default_level)) return 0;
  shim_slot_t* slot = shim_slot_get(handle);
  if (slot == NULL) return 0;
  if (!slot->zoom_observed) {
    slot->zoom_observed = 1;
    slot->zoom_epoch = 1;
  } else if (slot->zoom_observed_level != level && slot->zoom_epoch != ULLONG_MAX) {
    slot->zoom_epoch++;
  }
  slot->zoom_observed_level = level;
  out->level = level;
  out->default_level = default_level;
  out->epoch = slot->zoom_epoch;
  return 1;
}

int shim_zoom_observe(int handle, shim_zoom_state_t* out) {
  if (out == NULL) return 2;
  cef_browser_host_t* host = zoom_host(handle);
  if (host == NULL) return 1;
  int ok = zoom_read(handle, host, out);
  host->base.release(&host->base);
  return ok ? 0 : 4;
}

int shim_zoom_apply(int handle, int action, double restore_level,
                    shim_zoom_state_t* out) {
  if (out == NULL) return 2;
  if (action == SHIM_ZOOM_RESTORE && !isfinite(restore_level)) return 2;
  cef_browser_host_t* host = zoom_host(handle);
  if (host == NULL) return 1;
  cef_zoom_command_t command = CEF_ZOOM_COMMAND_RESET;
  switch (action) {
    case SHIM_ZOOM_IN: command = CEF_ZOOM_COMMAND_IN; break;
    case SHIM_ZOOM_OUT: command = CEF_ZOOM_COMMAND_OUT; break;
    case SHIM_ZOOM_RESET: command = CEF_ZOOM_COMMAND_RESET; break;
    case SHIM_ZOOM_RESTORE:
      host->set_zoom_level(host, restore_level);
      break;
    default:
      host->base.release(&host->base);
      return 2;
  }
  if (action != SHIM_ZOOM_RESTORE) {
    if (!host->can_zoom(host, command)) {
      /* CEF reports RESET unavailable when the browser is already at its
       * default. Treat only that observed state as an idempotent success. */
      if (action == SHIM_ZOOM_RESET && zoom_read(handle, host, out) &&
          out->level == out->default_level) {
        host->base.release(&host->base);
        return 0;
      }
      host->base.release(&host->base);
      return 3;
    }
    host->zoom(host, command);
  }
  int ok = zoom_read(handle, host, out);
  host->base.release(&host->base);
  return ok ? 0 : 4;
}
