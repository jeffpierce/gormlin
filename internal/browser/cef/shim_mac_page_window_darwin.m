//go:build darwin

#import <AppKit/AppKit.h>
#include <stdio.h>
#include "shim_mac_page_window.h"
#include "shim_mac_key_route.h"

extern void goCefMacPageReceipt(char* action, int handle, int browser_id,
                                long window_id, int x, int y, int w, int h,
                                char* detail);

/* Every attach, detach, close and visibility decision is an INFO receipt in
 * the Go log (module browser) naming handle, NSWindow id and stage rect. */
void shim_mac_page_receipt(const char* action, int handle, int browser_id,
                           long window_id, int x, int y, int w, int h,
                           const char* detail) {
  goCefMacPageReceipt((char*)action, handle, browser_id, window_id, x, y, w, h,
                      (char*)(detail ? detail : ""));
}

void shim_mac_page_receipt_record(const char* action, shim_mac_content_t* r,
                                  const char* detail) {
  if (!r) return;
  shim_mac_page_receipt(action, r->handle, r->browser_id, r->window_id, r->x,
                        r->y, r->width, r->height, detail);
}

static NSView* shell_view(void) {
  if (!g_window || !g_window->get_window_handle) return nil;
  return (NSView*)g_window->get_window_handle(g_window);
}

/* Takes the borrowed NSWindow of a freshly created Views window and makes it
 * a transparent, shadowless, non-activating page surface. Idempotent. */
void shim_mac_page_window_bind(shim_mac_page_window_t* pw, cef_window_t* window) {
  if (!pw || !window || pw->ns_window || ![NSThread isMainThread]) return;
  NSView* view = window->get_window_handle ?
      (NSView*)window->get_window_handle(window) : nil;
  NSWindow* nw = view ? [view window] : nil;
  if (!nw) {
    shim_mac_page_receipt("bind_pending", pw->handle, 0, 0, 0, 0, 0, 0,
                          "native_window_not_yet_available");
    return;
  }
  /* CEF titles Chrome-style Views windows whatever is_frameless says. */
  unsigned long mask_before = (unsigned long)[nw styleMask];
  [nw setStyleMask:NSWindowStyleMaskBorderless];
  [nw setOpaque:NO];
  [nw setBackgroundColor:[NSColor clearColor]];
  [nw setHasShadow:NO];
  [nw setReleasedWhenClosed:NO];
  [nw setHidesOnDeactivate:NO];
  [nw setExcludedFromWindowsMenu:YES];
  [nw setAnimationBehavior:NSWindowAnimationBehaviorNone];
  [nw setCollectionBehavior:[nw collectionBehavior] |
      NSWindowCollectionBehaviorFullScreenAuxiliary |
      NSWindowCollectionBehaviorIgnoresCycle];
  [[nw contentView] setWantsLayer:YES];
  /* A secure page's own window is never shared with screen capture. */
  shim_slot_t* page_slot = shim_slot_get(pw->handle);
  if (page_slot && page_slot->context_kind == SHIM_CONTEXT_SECURE) {
    [nw setSharingType:NSWindowSharingNone];
    shim_mac_page_receipt("secure_capture_excluded", pw->handle, 0, (long)[nw windowNumber],
                          0, 0, 0, 0, [nw sharingType] == NSWindowSharingNone
                                          ? "sharing_none" : "sharing_type_not_applied");
  }
  pw->ns_window = nw;
  pw->window_id = (long)[nw windowNumber];
  shim_mac_content_t* r = shim_mac_content_get(pw->handle);
  if (r && r->incarnation == pw->incarnation) {
    r->window = nw;
    r->window_id = pw->window_id;
    r->container = r->page = [nw contentView];
  }
  char detail[200];
  snprintf(detail, sizeof(detail), "class=%s style_mask=%lu was_style_mask=%lu opaque=%d level=%ld",
           [NSStringFromClass([nw class]) UTF8String],
           (unsigned long)[nw styleMask], mask_before, [nw isOpaque] ? 1 : 0, (long)[nw level]);
  shim_mac_shell_key_install();
  shim_mac_key_route_reinstall(4);
  shim_mac_page_receipt("window_bound", pw->handle, 0, pw->window_id, 0, 0,
                        pw->init_w, pw->init_h, detail);
}

static void order_out_own(shim_mac_content_t* r, const char* why) {
  if (!r->window) return;
  NSWindow* nw = (NSWindow*)r->window;
  NSWindow* parent = [nw parentWindow];
  int was = r->attached || [nw isVisible];
  if (parent) [parent removeChildWindow:nw];
  [nw orderOut:nil];
  r->attached = 0;
  if (was) shim_mac_page_receipt_record(why ? why : "detach", r, "ordered_out_kept_alive");
}

/* Every detach (hide, close, forget, destroy) first brings a page on the
 * shell stage back into its own window: the page window's Chrome widget owns
 * the Browser, so the view must be home before that window closes. */
void shim_mac_page_detach(shim_mac_content_t* r, const char* why) {
  if (!r || ![NSThread isMainThread]) return;
  shim_mac_stage_release(r, why);
  order_out_own(r, why);
}

/* Frame = stage rect in screen coordinates, then the occlusion mask. */
int shim_mac_page_window_sync(shim_mac_content_t* r) {
  if (!r->window) { r->failure = "content_window_pending"; return 0; }
  NSView* sv = shell_view();
  NSWindow* sw = sv ? [sv window] : nil;
  if (!sv || !sw) { r->failure = "content_parent_missing"; return 0; }
  NSWindow* nw = (NSWindow*)r->window;
  CGFloat y = [sv isFlipped] ? r->y : NSHeight([sv bounds]) - r->y - r->height;
  NSRect local = NSMakeRect(r->x, y, r->width, r->height);
  NSRect screen = [sw convertRectToScreen:[sv convertRect:local toView:nil]];
  if ([nw styleMask] != NSWindowStyleMaskBorderless)
    [nw setStyleMask:NSWindowStyleMaskBorderless];
  if (!NSEqualRects([nw frame], screen)) [nw setFrame:screen display:NO];
  if (!NSEqualRects([nw frame], screen)) { r->failure = "content_frame_not_stage_rect"; return 0; }
  if ([nw isOpaque]) [nw setOpaque:NO];
  if (![[nw backgroundColor] isEqual:[NSColor clearColor]])
    [nw setBackgroundColor:[NSColor clearColor]];
  if (shim_mac_stage_holds(r)) {
    /* On the shell stage: the panel insets place the page; container is its
     * NSView there. A mask failure is a receipt, not a hide (no ping-pong). */
    if (!shim_mac_stage_sync(r)) { r->failure = "stage_layout_failed"; return 0; }
    if (!shim_mac_regions_apply(r)) {
      shim_mac_page_receipt_record("stage_mask_failed", r, r->failure);
      r->failure = "none";
    }
    return 1;
  }
  if (!shim_mac_regions_apply(r) && strcmp(r->failure, "none") == 0)
    r->failure = "content_mask_failed";
  return strcmp(r->failure, "none") == 0;
}

/* Child of the shell, above it, never keyed or activated by being ordered in. */
void shim_mac_page_window_order(shim_mac_content_t* r, int want) {
  NSView* sv = shell_view();
  NSWindow* sw = sv ? [sv window] : nil;
  if (!r->window) return;
  NSWindow* nw = (NSWindow*)r->window;
  if (want) {
    /* A normal page shows on the shell stage (shim_mac_stage_host_darwin.m);
     * a secure page, or every page once a stage step was refused, in its own
     * window below. */
    int staged = shim_mac_stage_show(r);
    if (staged != 0 && (r->attached || [nw isVisible]))
      order_out_own(r, "detach_own_window_page_on_shell_stage");
    if (staged > 0) { r->ever_shown = 1; return; }
    if (staged < 0) { shim_mac_content_retry(r); return; } /* browser not created yet */
  } else {
    shim_mac_stage_release(r, "detach_hide");
  }
  if (want && sw && !r->attached) {
    [sw addChildWindow:nw ordered:NSWindowAbove];
    [nw orderFront:nil];
    r->attached = 1;
    r->ever_shown = 1;
    shim_mac_page_receipt_record("attach_show", r, [sw isKeyWindow] ? "shell_key" : "shell_not_key");
    shim_mac_window_census("after_attach_show", r->handle);
    shim_mac_window_census_settled("after_attach_show", r->handle);
  } else if (!want && (r->attached || [nw isVisible])) {
    shim_mac_page_detach(r, "detach_hide");
    shim_mac_window_census("after_detach_hide", r->handle);
  }
}

void shim_mac_page_window_make_key(int handle) {
  shim_mac_content_t* r = shim_mac_content_get(handle);
  if (r && !r->closing && shim_mac_stage_holds(r)) { shim_mac_stage_focus(handle); return; }
  if (!r || !r->window || !r->attached || r->closing) return;
  NSWindow* nw = (NSWindow*)r->window;
  if ([nw isKeyWindow]) return;
  [nw makeKeyWindow];
  shim_mac_page_receipt_record("make_key", r, [nw isKeyWindow] ? "key" : "not_key");
}

static void is_key_one(shim_mac_page_window_t* pw, void* arg) {
  if (pw->ns_window && pw->ns_window == (void*)[NSApp keyWindow]) *(int*)arg = 1;
}

int shim_mac_page_window_is_key(void) {
  int key = 0;
  shim_mac_page_registry_each(is_key_one, &key);
  return key;
}

