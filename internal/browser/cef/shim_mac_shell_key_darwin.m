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

void shim_mac_shell_key_install(void) {
  static id mouse_monitor, key_observer;
  if (mouse_monitor) return;
  mouse_monitor = [NSEvent addLocalMonitorForEventsMatchingMask:
      NSEventMaskLeftMouseDown | NSEventMaskRightMouseDown | NSEventMaskOtherMouseDown
      handler:^NSEvent*(NSEvent* event) {
    NSWindow* sw = shell_window();
    if (!sw || [event window] != sw || [sw isKeyWindow]) return event;
    /* A click on the page on the shell stage keys the window through AppKit
     * and focuses the page; it is not a shell click. A click in a hole is. */
    if (shim_mac_stage_hit(event))
      shim_mac_page_receipt("shell_key", g_shell_handle, 0, (long)[sw windowNumber], 0, 0, 0, 0,
                            "why=mouse_down_on_stage_page shell_focus_skipped=1");
    else
      shim_mac_shell_take_key("mouse_down");
    return event;
  }];
  [mouse_monitor retain];
  key_observer = [[NSNotificationCenter defaultCenter]
      addObserverForName:NSWindowDidBecomeKeyNotification object:nil queue:nil
      usingBlock:^(NSNotification* note) {
    NSWindow* sw = shell_window();
    if (!sw || [note object] != sw) return;
    if (shim_mac_stage_owns_responder())
      shim_mac_page_receipt("shell_key", g_shell_handle, 0, (long)[sw windowNumber], 0, 0, 0, 0,
                            "why=became_key_stage_page_has_focus shell_focus_skipped=1");
    else
      shim_mac_shell_take_key("became_key");
  }];
  [key_observer retain];
  /* Our key monitor must stay newest: Chrome page windows add their own. */
  shim_mac_key_route_reinstall(3);
  shim_mac_page_receipt("shell_key_installed", g_shell_handle, 0, 0, 0, 0, 0, 0, "mouse_monitor+became_key");
}
