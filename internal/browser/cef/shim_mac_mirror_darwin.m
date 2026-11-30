//go:build darwin

#import <AppKit/AppKit.h>
#import <QuartzCore/QuartzCore.h>
#import <dispatch/dispatch.h>
#include <stdio.h>
#include <string.h>
#include "shim_mac_mirror.h"
#include "shim_mac_page_window.h"

/* The shell mirror. While a normal page is shown, a view at the top of the
 * shell window's content view, at the stage rect and masked by the same holes
 * as the page window, draws the page's compositor output through a second
 * Core Animation remote layer (shim_mac_layer_host_darwin.m). The page window
 * itself becomes NSWindowSharingNone: the operator still sees and uses it,
 * capture sees the shell, which now contains the page. A window share of the
 * shell shows Chat or the page as the operator does; a display share shows
 * the mirror where the excluded page window sits. A secure page is never
 * mirrored and keeps its excluded window, so a share shows its area blank.
 * The page's context id can change (compositor recreated, GPU process
 * restart): it is rechecked on every refresh and every 250 ms. A page that
 * cannot be mirrored keeps a shareable page window, as before. */

@interface GormlinShellMirrorView : NSView @end
@implementation GormlinShellMirrorView
- (NSView*)hitTest:(NSPoint)point { (void)point; return nil; } /* input belongs to the page window */
- (BOOL)isAccessibilityElement { return NO; }
@end

static struct {
  int handle;
  uint64_t incarnation;
  GormlinShellMirrorView* view; /* owned; in the shell content view while attached */
  CALayer* flipped;             /* owned, as DisplayCALayerTree's maybe_flipped_layer_ */
  CALayer* host;                /* owned remote layer */
  uint32_t context;
  NSWindow* page_window;        /* borrowed: excluded from capture while attached */
  dispatch_source_t recheck;
  const char* unavailable;      /* last fallback cause reported for this incarnation */
  CFAbsoluteTime pending_since; /* first miss while waiting for a first frame, 0 if none */
} g_mirror;

static const double kPendingSeconds = 2.0; /* a newly shown page's first frame */
static int frames_not_yet(const char* cause) {
  return strcmp(cause, "no_layer_host_in_window_compositor_or_render_widget") == 0 ||
         strcmp(cause, "layer_host_has_no_context") == 0;
}

static NSView* shell_content(void) {
  return g_window && g_window->get_window_handle ? (NSView*)g_window->get_window_handle(g_window) : nil;
}

/* Visible level-0 windows a capture picker can offer: 1 is the goal. */
static int shareable_windows(void) {
  int n = 0;
  for (NSWindow* w in [NSApp windows])
    if ([w isVisible] && [w level] == NSNormalWindowLevel && [w sharingType] != NSWindowSharingNone) ++n;
  return n;
}

int shim_mac_mirror_probe_mode(void) {
  static int mode = -2;
  if (mode == -2) {
    mode = -1;
    NSString* path = [NSHomeDirectory() stringByAppendingPathComponent:@".gormlin/mac-mirror-probe"];
    NSString* text = [NSString stringWithContentsOfFile:path encoding:NSUTF8StringEncoding error:NULL];
    if (text) {
      NSString* t = [text stringByTrimmingCharactersInSet:[NSCharacterSet whitespaceAndNewlineCharacterSet]];
      mode = [t isEqualToString:@"c1"] ? 1 : [t isEqualToString:@"c2"] ? 2 : 0;
    }
  }
  return mode;
}

static void set_page_sharing(NSWindow* w, NSWindowSharingType type) {
  /* Probe c1: normal page windows stay shareable even while mirrored. */
  if (type == NSWindowSharingNone && shim_mac_mirror_probe_mode() == 1) type = NSWindowSharingReadOnly;
  if (w && [w sharingType] != type) [w setSharingType:type];
}

/* Probe receipt, about once a second while a probe launch has a page mirrored:
 * what macOS says about the page and shell windows while the operator types. */
static void probe_report(shim_mac_content_t* r) {
  static CFAbsoluteTime last;
  int mode = shim_mac_mirror_probe_mode();
  if (mode < 0 || !r || !r->window) return;
  CFAbsoluteTime now = CFAbsoluteTimeGetCurrent();
  if (now - last < 1.0) return;
  last = now;
  NSWindow* pw = (NSWindow*)r->window;
  NSView* sv = shell_content();
  NSWindow* sw = sv ? [sv window] : nil;
  char d[400];
  snprintf(d, sizeof(d), "probe=%s page_occluded_visible=%d page_visible=%d page_alpha=%.2f page_sharing=%lu"
           " page_key=%d page_level=%ld page_parent=%d shell_occluded_visible=%d shell_key=%d app_active=%d"
           " mirror_attached=%d context_id=%u",
           mode == 1 ? "c1" : mode == 2 ? "c2" : "base",
           ([pw occlusionState] & NSWindowOcclusionStateVisible) ? 1 : 0, [pw isVisible] ? 1 : 0,
           [pw alphaValue], (unsigned long)[pw sharingType], [pw isKeyWindow] ? 1 : 0, (long)[pw level],
           [pw parentWindow] == sw ? 1 : 0,
           sw && ([sw occlusionState] & NSWindowOcclusionStateVisible) ? 1 : 0, [sw isKeyWindow] ? 1 : 0,
           [NSApp isActive] ? 1 : 0, g_mirror.view != nil, g_mirror.context);
  shim_mac_page_receipt_record("mirror_probe", r, d);
}

static void stop_recheck(void) {
  if (!g_mirror.recheck) return;
  dispatch_source_cancel(g_mirror.recheck);
  dispatch_release(g_mirror.recheck);
  g_mirror.recheck = NULL;
}

static void drop_layers(void) {
  [g_mirror.view removeFromSuperview];
  [g_mirror.host removeFromSuperlayer];
  [g_mirror.host release];
  [g_mirror.flipped release];
  [g_mirror.view release];
  g_mirror.host = g_mirror.flipped = nil;
  g_mirror.view = nil;
  g_mirror.context = 0;
}

static void detach(shim_mac_content_t* r, const char* why) {
  int handle = g_mirror.handle;
  uint32_t context = g_mirror.context;
  int was_attached = g_mirror.view != nil;
  stop_recheck();
  drop_layers();
  set_page_sharing(g_mirror.page_window, NSWindowSharingReadOnly);
  g_mirror.page_window = nil;
  g_mirror.handle = 0;
  g_mirror.incarnation = 0;
  g_mirror.unavailable = NULL;
  g_mirror.pending_since = 0;
  if (!was_attached) return;
  char d[200];
  snprintf(d, sizeof(d), "why=%s context_id=%u page_sharing=read_only shareable_windows=%d",
           why, context, shareable_windows());
  if (r) shim_mac_page_receipt_record("mirror_released", r, d);
  else shim_mac_page_receipt("mirror_released", handle, 0, 0, 0, 0, 0, 0, d);
}

/* Fallback: the page window stays capturable and the reason is a receipt,
 * WARN once per cause and page lifetime. */
static void unavailable(shim_mac_content_t* r, const char* cause) {
  if (g_mirror.view) {
    drop_layers();
    stop_recheck();
  }
  set_page_sharing((NSWindow*)r->window, NSWindowSharingReadOnly);
  if (g_mirror.unavailable && strcmp(g_mirror.unavailable, cause) == 0) return;
  g_mirror.unavailable = cause;
  char tree[700];
  shim_mac_layer_host_describe((NSWindow*)r->window, tree, sizeof(tree));
  char d[900];
  snprintf(d, sizeof(d), "warn: cause=%s effect=page_window_stays_shareable shareable_windows=%d"
           " page_window_views:%s", cause, shareable_windows(), tree);
  shim_mac_page_receipt_record("mirror_unavailable", r, d);
}

/* No frames yet: the page window is excluded already (the mirror attaches on
 * a recheck within 250 ms) and the wait is DEBUG; past kPendingSeconds, or for
 * any other cause, it is the WARN fallback above. */
static void pending_or_unavailable(shim_mac_content_t* r, const char* cause) {
  CFAbsoluteTime now = CFAbsoluteTimeGetCurrent();
  if (!g_mirror.view && frames_not_yet(cause)) {
    if (!g_mirror.pending_since) {
      g_mirror.pending_since = now;
      set_page_sharing((NSWindow*)r->window, NSWindowSharingNone);
      if (goCefBrowserDebugEnabled()) {
        char d[160];
        snprintf(d, sizeof(d), "debug: cause=%s wait_ms=%.0f", cause, kPendingSeconds * 1000);
        shim_mac_page_receipt_record("mirror_pending", r, d);
      }
    }
    if (now - g_mirror.pending_since < kPendingSeconds) return;
  }
  unavailable(r, cause);
}

static void recheck_tick(void);

static void start_recheck(void) {
  if (g_mirror.recheck) return;
  g_mirror.recheck = dispatch_source_create(DISPATCH_SOURCE_TYPE_TIMER, 0, 0, dispatch_get_main_queue());
  if (!g_mirror.recheck) return;
  uint64_t ms = shim_mac_mirror_probe_mode() == 2 ? 16 : 250; /* probe c2: refresh every frame */
  dispatch_source_set_timer(g_mirror.recheck, dispatch_time(DISPATCH_TIME_NOW, ms * NSEC_PER_MSEC),
                            ms * NSEC_PER_MSEC, ms * NSEC_PER_MSEC / 10);
  dispatch_source_set_event_handler(g_mirror.recheck, ^{ recheck_tick(); });
  dispatch_resume(g_mirror.recheck);
}

/* The same alpha mask the page window carries (shim_content_regions_darwin.m),
 * so shell menus and popovers drawn over the stage stay visible in capture. */
static void copy_mask(shim_mac_content_t* r) {
  CALayer* source = [[(NSView*)r->container layer] mask];
  CALayer* target = [[g_mirror.view layer] mask];
  if (!source) { [[g_mirror.view layer] setMask:nil]; return; }
  if (target && [[target name] isEqualToString:[source name]] &&
      CGRectEqualToRect([target frame], [g_mirror.view bounds])) return;
  CALayer* mask = [[CALayer alloc] init];
  mask.frame = [g_mirror.view bounds];
  mask.name = [source name];
  mask.contentsScale = source.contentsScale;
  mask.contentsGravity = kCAGravityResize;
  mask.contents = source.contents;
  [[g_mirror.view layer] setMask:mask];
  [mask release];
}

static int build_view(uint32_t context, const char** cause) {
  CALayer* host = shim_mac_layer_host_create(context, cause);
  if (!host) return 0;
  GormlinShellMirrorView* view = [[GormlinShellMirrorView alloc] initWithFrame:NSZeroRect];
  [view setLayer:[CALayer layer]]; /* layer-hosting: the tree below is ours */
  [view setWantsLayer:YES];
  CALayer* flipped = [[CALayer alloc] init];
  flipped.geometryFlipped = YES;
  flipped.anchorPoint = CGPointZero;
  flipped.autoresizingMask = kCALayerWidthSizable | kCALayerHeightSizable;
  [flipped addSublayer:host];
  [[view layer] addSublayer:flipped];
  [[view layer] setMasksToBounds:YES];
  g_mirror.view = view;
  g_mirror.flipped = flipped;
  g_mirror.host = host;
  g_mirror.context = context;
  return 1;
}

/* Stage rect (shell DIP, top-left) -> the mirror view frame, on top. */
static void place(shim_mac_content_t* r, NSView* sv) {
  CGFloat y = [sv isFlipped] ? r->y : NSHeight([sv bounds]) - r->y - r->height;
  NSRect frame = NSMakeRect(r->x, y, r->width, r->height);
  if ([g_mirror.view superview] != sv || [[sv subviews] lastObject] != g_mirror.view)
    [sv addSubview:g_mirror.view positioned:NSWindowAbove relativeTo:nil];
  if (!NSEqualRects([g_mirror.view frame], frame)) {
    [g_mirror.view setFrame:frame]; /* AppKit places the view's own layer; setting it drew at x=0 (2026-11-07) */
    [g_mirror.flipped setFrame:[g_mirror.view bounds]];
    if (goCefBrowserDebugEnabled()) {
      CGRect l = [[g_mirror.view layer] frame]; char d[200];
      snprintf(d, sizeof(d), "debug: frame=%.0f,%.0f,%.0fx%.0f layer_frame=%.0f,%.0f,%.0fx%.0f context_id=%u"
               " geometry_revision=%llu", NSMinX(frame), NSMinY(frame), NSWidth(frame), NSHeight(frame), l.origin.x,
               l.origin.y, l.size.width, l.size.height, g_mirror.context, (unsigned long long)r->geometry_revision);
      shim_mac_page_receipt_record("mirror_geometry", r, d);
    }
  }
}

void shim_mac_mirror_update(shim_mac_content_t* r) {
  if (![NSThread isMainThread] || !r || r->closing || !r->window) return;
  shim_slot_t* slot = shim_slot_get(r->handle);
  if (!slot || !shim_kind_is_host_readable(slot->context_kind)) return; /* secure: never mirrored */
  if (g_mirror.handle && (g_mirror.handle != r->handle || g_mirror.incarnation != r->incarnation))
    detach(shim_mac_content_get(g_mirror.handle), "retargeted");
  NSView* sv = shell_content();
  if (!sv || ![sv window]) { unavailable(r, "shell_content_view_missing"); return; }
  if (!g_mirror.handle) {
    g_mirror.handle = r->handle;
    g_mirror.incarnation = r->incarnation;
    g_mirror.page_window = (NSWindow*)r->window;
  }
  const char* cause = "none";
  uint32_t context = shim_mac_layer_host_page_context((NSWindow*)r->window, &cause);
  if (!context) { pending_or_unavailable(r, cause); start_recheck(); return; }
  const char* source = cause;
  int attaching = g_mirror.view == nil;
  if (attaching && !build_view(context, &cause)) { unavailable(r, cause); return; }
  uint32_t was = g_mirror.context;
  if (context != was) {
    shim_mac_layer_host_set_context(g_mirror.host, context);
    g_mirror.context = context;
  }
  place(r, sv);
  copy_mask(r);
  set_page_sharing((NSWindow*)r->window, NSWindowSharingNone);
  start_recheck();
  g_mirror.unavailable = NULL;
  g_mirror.pending_since = 0;
  char d[320]; CGRect l = [[g_mirror.view layer] frame];
  if (attaching) {
    snprintf(d, sizeof(d), "context_id=%u source=%s page_window=%ld page_sharing=%lu shareable_windows=%d"
             " mirror_frame=%.0f,%.0f,%.0fx%.0f layer_frame=%.0f,%.0f,%.0fx%.0f holes=%d", context, source,
             (long)[(NSWindow*)r->window windowNumber], (unsigned long)[(NSWindow*)r->window sharingType],
             shareable_windows(), NSMinX([g_mirror.view frame]), NSMinY([g_mirror.view frame]),
             NSWidth([g_mirror.view frame]), NSHeight([g_mirror.view frame]), l.origin.x, l.origin.y,
             l.size.width, l.size.height, r->hole_count);
    shim_mac_page_receipt_record("mirror_attached", r, d);
  } else if (context != was) {
    snprintf(d, sizeof(d), "from=%u to=%u source=refresh", was, context);
    shim_mac_page_receipt_record("mirror_context_changed", r, d);
  }
}

static void recheck_tick(void) {
  shim_mac_content_t* r = shim_mac_content_get(g_mirror.handle);
  if (!r || r->incarnation != g_mirror.incarnation || r->closing) {
    g_mirror.page_window = nil; /* may already be gone; never touch it */
    detach(NULL, "record_gone");
    return;
  }
  probe_report(r);
  if (shim_mac_mirror_probe_mode() == 2 && g_mirror.view) {
    [CATransaction flush];
    [[g_mirror.view window] displayIfNeeded];
  }
  const char* cause = "none";
  uint32_t context = shim_mac_layer_host_page_context((NSWindow*)r->window, &cause);
  if (context && context == g_mirror.context && g_mirror.view) return;
  if (!context) {
    if (g_mirror.view) {
      char d[160];
      snprintf(d, sizeof(d), "warn: from=%u cause=%s effect=page_window_shareable_until_it_returns",
               g_mirror.context, cause);
      shim_mac_page_receipt_record("mirror_context_lost", r, d);
      drop_layers();
      set_page_sharing((NSWindow*)r->window, NSWindowSharingReadOnly);
    } else {
      pending_or_unavailable(r, cause); /* WARN once the first frame is overdue */
    }
    return; /* keep polling: the page may get a context later */
  }
  if (g_mirror.view) {
    char d[120];
    snprintf(d, sizeof(d), "from=%u to=%u source=recheck_250ms", g_mirror.context, context);
    shim_mac_page_receipt_record("mirror_context_changed", r, d);
    shim_mac_layer_host_set_context(g_mirror.host, context);
    g_mirror.context = context;
    return;
  }
  shim_mac_mirror_update(r); /* first context, or one that came back */
}

void shim_mac_mirror_release(shim_mac_content_t* r, const char* why) {
  if (![NSThread isMainThread] || !r || !g_mirror.handle) return;
  if (g_mirror.handle != r->handle || g_mirror.incarnation != r->incarnation) return;
  detach(r, why ? why : "release");
}

void shim_mac_mirror_shell_destroyed(void) {
  if (!g_mirror.handle) return;
  g_mirror.page_window = nil;
  detach(NULL, "shell_window_destroyed");
}
