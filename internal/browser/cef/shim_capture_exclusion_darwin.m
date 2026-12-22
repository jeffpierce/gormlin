//go:build darwin

#import <AppKit/AppKit.h>
#include "shim_views_private.h"

/* Screen-capture exclusion of the shell window while a secure tab is on stage
 * (each secure page's own window also asks for it, shim_mac_page_window_darwin.m;
 * on macOS the request is not proof, internal/browser/securecapture).
 * Main thread. Returns 1 when applied; *readback is the NSWindowSharingType. */
int shim_capture_exclusion_set(int on, unsigned int* readback, unsigned int* native_error) {
  *readback = 0;
  *native_error = 0;
  if (![NSThread isMainThread] || g_window == NULL || g_window->get_window_handle == NULL) return 0;
  NSView* view = (NSView*)g_window->get_window_handle(g_window);
  NSWindow* window = view ? [view window] : nil;
  if (!window) return 0;
  [window setSharingType:on ? NSWindowSharingNone : NSWindowSharingReadOnly];
  *readback = (unsigned int)[window sharingType];
  return 1;
}
