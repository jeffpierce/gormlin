//go:build darwin

#import <AppKit/AppKit.h>
#include "shim_internal.h"

int shim_mac_extension_same_window(cef_window_handle_t first, cef_window_handle_t second) {
  NSWindow* a = [(NSView*)first window];
  return a && a == [(NSView*)second window];
}

int shim_mac_extension_window_visibility(cef_window_handle_t native,
    cef_window_handle_t shell, int visible) {
  NSWindow* window = [(NSView*)native window];
  if (!window || window == [(NSView*)shell window]) return 0;
  if (visible) [window orderFront:nil];
  else [window orderOut:nil];
  return !![window isVisible] == visible;
}
