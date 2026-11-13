//go:build darwin

#import <AppKit/AppKit.h>
#include "shim_mac_page_window.h"
#include "shim_mac_key_route.h"

/* The shell must hold key and its CEF view must hold focus whenever the
 * operator clicks it or it becomes key, even if a page child window was key.
 * Without this the page keeps AppKit key status and typing, Cmd-A and Cmd-Q
 * never reach the shell. Each decision is a shell_key receipt. */
static NSWindow* shell_window(void) {
  if (!g_window || !g_window->get_window_handle) return nil;
  return [(NSView*)g_window->get_window_handle(g_window) window];
}

void shim_mac_shell_take_key(const char* why) {
  NSWindow* sw = shell_window();
  if (!sw || g_shell_handle <= 0) return;
  int was_key = [sw isKeyWindow];
  int page_was_key = shim_mac_page_window_is_key();
  if (!was_key) [sw makeKeyWindow];
  cef_browser_t* browser = shim_table_get(g_shell_handle);
  cef_browser_host_t* host = browser ? browser->get_host(browser) : NULL;
  shim_views_request_focus(g_shell_handle);
  if (host) { host->set_focus(host, 1); host->base.release(&host->base); }
  char detail[160];
  snprintf(detail, sizeof(detail), "why=%s shell_was_key=%d page_was_key=%d shell_key_now=%d",
           why, was_key, page_was_key, [sw isKeyWindow] ? 1 : 0);
  shim_mac_page_receipt("shell_key", g_shell_handle, 0, (long)[sw windowNumber], 0, 0, 0, 0, detail);
}

void shim_mac_shell_reclaim_key(void) {
  /* A shell focus request (Cmd-L from a page, the address bar) needs the shell
   * window key whether a page window or nothing holds key status. */
  NSWindow* sw = shell_window();
  if (shim_mac_page_window_is_key() || (sw && ![sw isKeyWindow]))
    shim_mac_shell_take_key("shell_focus_request");
}

static void page_of_window(shim_mac_page_window_t* pw, void* arg) {
  void** probe = (void**)arg;
  if (pw->ns_window == probe[0]) probe[1] = pw;
}

/* A page is its own window. AppKit uses up the click that makes a window key
 * unless the window is key already, so a click into a page after a click in
 * the shell only moved the keyboard: the field under the pointer took no focus
 * and showed no caret, and the keys typed next went to the page body
 * (witnessed 2026-11-13 in a split window). While one of Gormlin's windows
 * holds key status, the page is made key here, before the click is
 * dispatched, so the click is delivered as a click. When no Gormlin window is
 * key, the click is the one that activates the application from outside, and
 * it stays AppKit's: it brings Gormlin forward and presses nothing, as in
 * every other browser. */
static void page_take_key_for_click(NSEvent* event) {
  NSWindow* w = [event window];
  if (!w || [w isKeyWindow] || [NSApp keyWindow] == nil) return;
  void* probe[2] = {(void*)w, NULL};
  shim_mac_page_registry_each(page_of_window, probe);
  if (probe[1]) shim_mac_page_window_make_key(((shim_mac_page_window_t*)probe[1])->handle);
}

void shim_mac_shell_key_install(void) {
  static id mouse_monitor, key_observer;
  if (mouse_monitor) return;
  mouse_monitor = [NSEvent addLocalMonitorForEventsMatchingMask:
      NSEventMaskLeftMouseDown | NSEventMaskRightMouseDown | NSEventMaskOtherMouseDown
      handler:^NSEvent*(NSEvent* event) {
    NSWindow* sw = shell_window();
    if (sw && [event window] == sw && ![sw isKeyWindow]) shim_mac_shell_take_key("mouse_down");
    else page_take_key_for_click(event);
    return event;
  }];
  [mouse_monitor retain];
  key_observer = [[NSNotificationCenter defaultCenter]
      addObserverForName:NSWindowDidBecomeKeyNotification object:nil queue:nil
      usingBlock:^(NSNotification* note) {
    NSWindow* sw = shell_window();
    if (sw && [note object] == sw) shim_mac_shell_take_key("became_key");
  }];
  [key_observer retain];
  /* Our key monitor must stay newest: Chrome page windows add their own. */
  shim_mac_key_route_reinstall(3);
  shim_mac_page_receipt("shell_key_installed", g_shell_handle, 0, 0, 0, 0, 0, 0, "mouse_monitor+became_key");
}
