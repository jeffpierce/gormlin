//go:build darwin

#import <AppKit/AppKit.h>
#import <dispatch/dispatch.h>
#include <stdio.h>
#include "shim_mac_stage_private.h"

/* The screen-share picker lists on-screen app windows. After every page host
 * switch the app's visible NSWindows are one receipt: windowNumber,
 * sharingType, frame, level, parent and a title class. A window title can be
 * a page title, so only "Gormlin", "empty" or its length is logged, never the
 * text. shareable_normal counts visible level-0 windows that capture can see:
 * 1 is the goal whatever tab is shown. The immediate census is DEBUG; the
 * settled one (500 ms later, once AppKit and CEF have finished the switch) is
 * the INFO receipt. The settled variant captures `after` in a block: pass a
 * string literal. */
static const char* title_class(NSWindow* w, char* buf, size_t n) {
  NSString* t = [w title];
  if ([t length] == 0) return "empty";
  if ([t isEqualToString:@"Gormlin"]) return "Gormlin";
  snprintf(buf, n, "other_len_%lu", (unsigned long)[t length]);
  return buf;
}

static void census(const char* after, int handle, int debug) {
  if (![NSThread isMainThread] || (debug && !goCefBrowserDebugEnabled())) return;
  char detail[1800];
  size_t used = 0;
  int visible = 0, shareable = 0, hidden = 0;
  NSWindow* key = [NSApp keyWindow];
  for (NSWindow* w in [NSApp windows]) {
    if (![w isVisible]) { ++hidden; continue; }
    ++visible;
    /* Child windows count: Teams listed the shell's child page window. */
    if ([w level] == NSNormalWindowLevel && [w sharingType] != NSWindowSharingNone)
      ++shareable;
    if (visible > 12 || used >= sizeof(detail) - 200) continue;
    char tb[32];
    NSRect f = [w frame];
    int n = snprintf(detail + used, sizeof(detail) - used,
        " [#%ld share=%lu frame=%.0f,%.0f,%.0fx%.0f level=%ld parent=%ld children=%lu"
        " key=%d title=%s class=%s]",
        (long)[w windowNumber], (unsigned long)[w sharingType], NSMinX(f), NSMinY(f),
        NSWidth(f), NSHeight(f), (long)[w level],
        [w parentWindow] ? (long)[[w parentWindow] windowNumber] : 0L,
        (unsigned long)[[w childWindows] count], w == key ? 1 : 0,
        title_class(w, tb, sizeof(tb)), [NSStringFromClass([w class]) UTF8String]);
    if (n > 0) used += (size_t)n < sizeof(detail) - used ? (size_t)n : sizeof(detail) - used - 1;
  }
  /* A Chrome popup anchored to the ordered-out page window stays hidden: it
   * shows up only in hidden= and the staged own window's child count. */
  NSWindow* own = shim_mac_stage_own_window();
  char staged[96] = "none";
  if (own)
    snprintf(staged, sizeof(staged), "#%ld visible=%d children=%lu", (long)[own windowNumber],
             [own isVisible] ? 1 : 0, (unsigned long)[[own childWindows] count]);
  char head[2100];
  snprintf(head, sizeof(head),
           "%safter=%s visible=%d shareable_normal=%d hidden=%d staged_handle=%d"
           " staged_own_window=%s windows:%s",
           debug ? "debug: " : "", after ? after : "unknown", visible, shareable, hidden,
           g_mac_stage.handle, staged, used ? detail : " none");
  shim_mac_page_receipt("window_census", handle, 0, 0, 0, 0, 0, 0, head);
}

void shim_mac_window_census(const char* after, int handle) { census(after, handle, 1); }

void shim_mac_window_census_settled(const char* after, int handle) {
  const char* name = after ? after : "unknown";
  dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 500 * NSEC_PER_MSEC),
                 dispatch_get_main_queue(), ^{
    char settled[96];
    snprintf(settled, sizeof(settled), "%s_settled_500ms", name);
    census(settled, handle, 0);
  });
}
