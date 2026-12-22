//go:build darwin

#import <AppKit/AppKit.h>
#include "shim_lifecycle.h"

/* A child window is detached from its parent first, so ordering the parent
 * front cannot bring it back; then it is ordered out and asked again. AppKit
 * windows are only touched on the main thread. */
int shim_window_native_hide(uintptr_t native_handle) {
  if (!native_handle || ![NSThread isMainThread]) return 0;
  NSWindow* window = (NSWindow*)(void*)native_handle;
  NSWindow* parent = [window parentWindow];
  if (parent) [parent removeChildWindow:window];
  [window orderOut:nil];
  return ![window isVisible];
}
