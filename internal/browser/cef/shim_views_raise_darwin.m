//go:build darwin

#import <AppKit/AppKit.h>
#include "shim_views_private.h"
#include "shim_views_raise.h"

/* CEF's macOS window handle is an NSView*; its window is the shell NSWindow. */
static NSWindow* raise_shell_window(void) {
  if (g_window == NULL || g_window->get_window_handle == NULL) return nil;
  return [(NSView*)g_window->get_window_handle(g_window) window];
}

/* Activating the application lets AppKit give key status back to the window
 * that last had it, a page window or the shell, so typing carries on where it
 * was. Views' activate would make the shell key and take the keyboard from a
 * page, and Views' restore ends full screen; neither is used here. A
 * minimized window is deminiaturized; a hidden application is unhidden. */
int shim_views_window_raise(void) {
  @autoreleasepool {
    NSWindow* sw;
    int bits;
    if (g_window == NULL || g_window->is_closed(g_window)) return 0;
    sw = raise_shell_window();
    if (sw == nil) return 0;
    bits = SHIM_RAISE_LIVE;
    if ([NSApp isActive]) bits |= SHIM_RAISE_WAS_ACTIVE;
    if ([NSApp isHidden]) {
      bits |= SHIM_RAISE_WAS_HIDDEN;
      [NSApp unhide:nil];
    }
    if ([sw isMiniaturized]) {
      bits |= SHIM_RAISE_WAS_MINIMIZED;
      [sw deminiaturize:nil];
    }
    [NSApp activateIgnoringOtherApps:YES];
    [sw orderFront:nil];
    return bits;
  }
}

/* Active means the application is the active one and its window is on screen;
 * a page window may hold key status, so the shell's own key status is not
 * the test. */
int shim_views_window_active(void) {
  @autoreleasepool {
    NSWindow* sw;
    if (g_window == NULL || g_window->is_closed(g_window)) return -1;
    sw = raise_shell_window();
    if (sw == nil) return -1;
    return [NSApp isActive] && [sw isVisible] && ![sw isMiniaturized] ? 1 : 0;
  }
}
