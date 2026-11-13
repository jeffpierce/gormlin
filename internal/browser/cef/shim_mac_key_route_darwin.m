//go:build darwin

#import <AppKit/AppKit.h>
#include "shim_internal.h"
#include "shim_mac_key_route.h"

#include "shim_mac_page_window.h"

/* target: the window holding key status when the key was seen (0 none,
 * 1 shell, 2 a page window, 3 another window); responder: the class of that
 * window's first responder, the object AppKit hands the key to. */
extern void goCefMacKeyRoute(int stage, int key, int modifiers, int handled, int quit,
                             int target, char* responder);

static int key_target(const char** responder) {
  NSWindow* key = [NSApp keyWindow];
  *responder = "";
  if (!key) return 0;
  id first = [key firstResponder];
  if (first) *responder = [NSStringFromClass([first class]) UTF8String];
  if (shim_mac_page_window_is_key()) return 2;
  NSView* shell = (g_window && g_window->get_window_handle)
      ? (NSView*)g_window->get_window_handle(g_window) : nil;
  return (shell && [shell window] == key) ? 1 : 3;
}
extern void goCefMacKeyMonitorInstalled(int reason, int generation, int replaced);

/* Bits shared with mac_key_route_darwin.go. */
enum { KEY_COMMAND = 1, KEY_SHIFT = 2, KEY_OPTION = 4, KEY_CONTROL = 8 };

static id g_key_monitor = nil;
static int g_key_monitor_generation = 0;

static int modifierBits(NSEventModifierFlags flags) {
  int bits = 0;
  if (flags & NSEventModifierFlagCommand) bits |= KEY_COMMAND;
  if (flags & NSEventModifierFlagShift) bits |= KEY_SHIFT;
  if (flags & NSEventModifierFlagOption) bits |= KEY_OPTION;
  if (flags & NSEventModifierFlagControl) bits |= KEY_CONTROL;
  return bits;
}

/* The shortcut's letter or digit only; anything else is reported as other. */
static int shortcutChar(NSEvent* event) {
  NSString* chars = [[event charactersIgnoringModifiers] lowercaseString];
  if ([chars length] != 1) return 0;
  unichar c = [chars characterAtIndex:0];
  if ((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')) return (int)c;
  return '?';
}

/* Command-Q and Option-Command-Q (Quit and Keep Windows) both mean quit.
 * Control or Shift makes it a different shortcut. */
BOOL shim_mac_key_is_quit(NSEvent* event) {
  if ([event type] != NSEventTypeKeyDown) return NO;
  NSEventModifierFlags flags = [event modifierFlags];
  if ((flags & NSEventModifierFlagCommand) == 0) return NO;
  if (flags & (NSEventModifierFlagControl | NSEventModifierFlagShift)) return NO;
  return shortcutChar(event) == 'q';
}

void shim_mac_key_route_report(NSEvent* event, int stage, int handled) {
  if ([event type] != NSEventTypeKeyDown) return;
  NSEventModifierFlags flags = [event modifierFlags];
  /* Only a Command shortcut's letter is reported; a plain key reports 0. */
  int key = (flags & NSEventModifierFlagCommand) ? shortcutChar(event) : 0;
  const char* responder = "";
  int target = key_target(&responder);
  goCefMacKeyRoute(stage, key, modifierBits(flags), handled,
                   shim_mac_key_is_quit(event) ? 1 : 0, target, (char*)responder);
}

void shim_mac_key_route_install(void) {
  if (g_key_monitor != nil) return;
  shim_mac_key_route_reinstall(1);
}

void shim_mac_key_route_reinstall(int reason) {
  int replaced = 0;
  if (g_key_monitor != nil) {
    [NSEvent removeMonitor:g_key_monitor];
#if !__has_feature(objc_arc)
    [g_key_monitor release];
#endif
    g_key_monitor = nil;
    replaced = 1;
  }
  /* Command-Q is acted on here and consumed; every other event passes
   * through unchanged and is only observed. */
  g_key_monitor = [NSEvent addLocalMonitorForEventsMatchingMask:NSEventMaskKeyDown
                                                        handler:^NSEvent*(NSEvent* event) {
    if (!shim_mac_key_is_quit(event)) {
      shim_mac_key_route_report(event, SHIM_MAC_KEY_STAGE_LOCAL_MONITOR, 0);
      return event;
    }
    shim_mac_key_route_report(event, SHIM_MAC_KEY_STAGE_LOCAL_MONITOR, 1);
    shim_mac_request_application_quit();
    return nil;
  }];
#if !__has_feature(objc_arc)
  [g_key_monitor retain];
#endif
  goCefMacKeyMonitorInstalled(reason, ++g_key_monitor_generation, replaced);
}

int shim_mac_key_route_cef_quit(int windows_key_code, unsigned int cef_modifiers) {
  int bits = 0;
  if (cef_modifiers & EVENTFLAG_COMMAND_DOWN) bits |= KEY_COMMAND;
  if (cef_modifiers & EVENTFLAG_SHIFT_DOWN) bits |= KEY_SHIFT;
  if (cef_modifiers & EVENTFLAG_ALT_DOWN) bits |= KEY_OPTION;
  if (cef_modifiers & EVENTFLAG_CONTROL_DOWN) bits |= KEY_CONTROL;
  if ((bits & KEY_COMMAND) == 0) return 0;
  int key = windows_key_code & 0xffff;
  int ch = (key >= 'A' && key <= 'Z') ? key + ('a' - 'A')
         : (key >= '0' && key <= '9') ? key : '?';
  int quit = ch == 'q' && (bits & (KEY_CONTROL | KEY_SHIFT)) == 0;
  const char* responder = "";
  int target = key_target(&responder);
  goCefMacKeyRoute(SHIM_MAC_KEY_STAGE_CEF_PRE_KEY, ch, bits, quit, quit, target, (char*)responder);
  if (!quit) return 0;
  shim_mac_request_application_quit();
  return 1;
}
