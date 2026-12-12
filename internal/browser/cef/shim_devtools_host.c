//go:build windows || linux

#include "shim_internal.h"

void shim_devtools_reject(shim_lifecycle_browser_t* e, const char* cause, int error) {
  e->close_on_created = 1;
  shim_secure_surface_receipt("devtools_window", (char*)cause, "show_refused",
                             e->profile, e->browser_id, error);
}

void shim_devtools_prepare(shim_lifecycle_browser_t* e, shim_lifecycle_browser_t* opener,
                           cef_window_info_t* wi) {
  /* Secure profile creation has already established the hidden fallback. CEF
   * cannot veto this callback, even when an individual frame cannot be made. */
  uintptr_t frame = 0;
  int error = 0;
  if (e) {
    e->secure_devtools = 1;
    if (!e->close_on_created) {
      e->root_window_token = shim_lifecycle_window_reserve(SHIM_WINDOW_DEVTOOLS);
      if (e->root_window_token) frame = shim_devtools_frame_create(e, &error);
      if (frame) {
        e->devtools_frame = frame;
        shim_lifecycle_window_profile(e->root_window_token, e->profile);
        shim_lifecycle_window_bind(e->root_window_token, frame);
      } else {
        shim_lifecycle_window_retire(e->root_window_token);
        e->root_window_token = 0;
        shim_devtools_reject(e, "native_frame_unavailable", error);
      }
    } else {
      shim_devtools_reject(e, "secure_signed_out", 0);
    }
  } else {
    shim_secure_surface_receipt("devtools_window", "lifecycle_reservation_failed",
                                "creation_quarantined", opener->profile, opener->browser_id, 0);
  }
  shim_devtools_child_info(wi, frame);
}

void shim_devtools_poll(void) {
  shim_devtools_platform_poll();
  for (shim_lifecycle_browser_t* e = shim_lifecycle_browsers; e; e = e->next) {
    if (!e->secure_devtools || !e->created || e->retired || e->closing) continue;
    if (!e->window_bound) shim_lifecycle_bind_browser_window(e);
    if (e->close_on_created && !e->closing) {
      int rc = shim_lifecycle_close(e->token, shim_lifecycle_attempt, SHIM_LIFECYCLE_CLOSE_NEVER_SHOWN);
      if (rc <= 0) {
        shim_secure_surface_receipt("devtools_window", "quarantined_creation", "close_failed",
                                    e->profile, e->browser_id, rc);
        e->close_on_created = 0; /* Sign-out/shutdown still owns settlement. */
      }
    }
  }
}
