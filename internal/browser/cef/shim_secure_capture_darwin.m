//go:build darwin

#import <AppKit/AppKit.h>
#include "shim_internal.h"
#include "shim_secure_capture.h"

int shim_secure_capture_handle(int handle) {
  shim_slot_t* slot = shim_slot_get(handle);
  if (slot != NULL && slot->context_kind == SHIM_CONTEXT_SECURE) return 1;
  return handle > 0 && shim_profile_for_browser(shim_lifecycle_browser_key(handle)) != 0;
}

/* NSWindowSharingNone keeps a window out of screen captures; setSharingType
 * reports no error, so the readback is the proof. */
int shim_mac_secure_capture_gate(void* ns_window, int handle, int browser_id, int surface) {
  NSWindow* window = (NSWindow*)ns_window;
  unsigned int readback = 0;
  int found = window != nil && [NSThread isMainThread];
  if (found) {
    [window setSharingType:NSWindowSharingNone];
    readback = (unsigned int)[window sharingType];
  }
  return goCefSecureCaptureDecide(handle, browser_id, surface, found, found, readback, 0);
}
