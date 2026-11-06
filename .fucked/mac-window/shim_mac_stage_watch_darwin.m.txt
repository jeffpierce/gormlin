//go:build darwin

#import <AppKit/AppKit.h>
#include <stdio.h>
#include "shim_mac_stage_private.h"

/* Chrome-side UI of a staged page (an extension popup, a bubble, a tab-modal
 * dialog, an autofill dropdown) is a Views widget, i.e. its own NSWindow
 * parented to the widget Chrome believes hosts the Browser or its contents. While a page is on stage, every other window that
 * changes occlusion or becomes key is a receipt naming the window it hangs
 * from: "shell" (shown where the operator sees the page) or
 * "staged_own_window" (the ordered-out page window). Chromium keeps a child of
 * a hidden parent ordered out, so a popup anchored there never appears; that
 * case shows only as a rise of the census hidden= count with no receipt here.
 * Titles are counted, never logged. */

NSWindow* shim_mac_stage_own_window(void) {
  shim_mac_page_window_t* pw = g_mac_stage.pw;
  if (!g_mac_stage.handle || !pw || !shim_mac_page_registry_has(pw)) return nil;
  return (NSWindow*)pw->ns_window;
}

static void page_window_one(shim_mac_page_window_t* pw, void* arg) {
  void** probe = (void**)arg;
  if (pw->ns_window && pw->ns_window == probe[0]) probe[1] = pw;
}

static int is_page_window(NSWindow* w) {
  void* probe[2] = {(void*)w, NULL};
  shim_mac_page_registry_each(page_window_one, probe);
  return probe[1] != NULL;
}

static const char* hangs_from(NSWindow* parent) {
  if (!parent) return "none";
  if (parent == shim_mac_stage_shell_window()) return "shell";
  if (parent == shim_mac_stage_own_window()) return "staged_own_window";
  return is_page_window(parent) ? "other_page_window" : "other";
}

/* One receipt per (window, visible, key, parent) state. */
#define SEEN_MAX 16
static struct { long number; int visible, key; void* parent; } g_seen[SEEN_MAX];
static int g_seen_next;

static int seen_before(long number, int visible, int key, void* parent) {
  for (int i = 0; i < SEEN_MAX; ++i)
    if (g_seen[i].number == number && g_seen[i].visible == visible &&
        g_seen[i].key == key && g_seen[i].parent == parent) return 1;
  g_seen[g_seen_next].number = number;
  g_seen[g_seen_next].visible = visible;
  g_seen[g_seen_next].key = key;
  g_seen[g_seen_next].parent = parent;
  g_seen_next = (g_seen_next + 1) % SEEN_MAX;
  return 0;
}

static void observe(NSNotification* note, const char* event) {
  NSWindow* w = [note object];
  if (!g_mac_stage.handle || ![w isKindOfClass:[NSWindow class]]) return;
  if (w == shim_mac_stage_shell_window() || is_page_window(w)) return;
  NSWindow* parent = [w parentWindow];
  int visible = [w isVisible] ? 1 : 0, key = [w isKeyWindow] ? 1 : 0;
  if (seen_before((long)[w windowNumber], visible, key, (void*)parent)) return;
  NSRect f = [w frame];
  shim_mac_stage_note("stage_chrome_window", NULL, g_mac_stage.handle,
      "event=%s window=#%ld hangs_from=%s parent=#%ld visible=%d key=%d level=%ld"
      " frame=%.0f,%.0f,%.0fx%.0f share=%lu class=%s title_len=%lu",
      event, (long)[w windowNumber], hangs_from(parent),
      parent ? (long)[parent windowNumber] : 0L, visible, key, (long)[w level],
      NSMinX(f), NSMinY(f), NSWidth(f), NSHeight(f), (unsigned long)[w sharingType],
      [NSStringFromClass([w class]) UTF8String], (unsigned long)[[w title] length]);
}

void shim_mac_stage_watch_install(void) {
  static id occlusion, became_key;
  if (occlusion) return;
  NSNotificationCenter* center = [NSNotificationCenter defaultCenter];
  occlusion = [[center addObserverForName:NSWindowDidChangeOcclusionStateNotification
                                   object:nil queue:nil
                               usingBlock:^(NSNotification* n) {
    observe(n, "occlusion_changed");
  }] retain];
  became_key = [[center addObserverForName:NSWindowDidBecomeKeyNotification
                                    object:nil queue:nil
                                usingBlock:^(NSNotification* n) {
    observe(n, "became_key");
  }] retain];
  shim_mac_stage_note("stage_watch_installed", NULL, g_mac_stage.handle,
                      "observers=occlusion_changed+became_key scope=windows_other_than_shell_and_pages");
}
