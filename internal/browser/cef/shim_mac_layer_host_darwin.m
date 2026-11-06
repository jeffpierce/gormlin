//go:build darwin

#import <AppKit/AppKit.h>
#import <QuartzCore/QuartzCore.h>
#import <objc/message.h>
#import <objc/runtime.h>
#include <string.h>
#include "shim_mac_mirror.h"

/* PRIVATE API, isolated here. Chromium shows GPU-process compositor output in
 * the browser process with QuartzCore's private CALayerHost: a layer whose
 * contextId names a CAContext and which draws that context's layer tree
 * (ui/accelerated_widget_mac/display_ca_layer_tree.mm, DisplayCALayerTree::
 * GotCALayerFrame; declared in ui/base/cocoa/remote_layer_api.h). Each
 * RenderWidgetHostViewCocoa layer holds one under a geometry-flipped layer.
 * The shell mirror is a second CALayerHost on the same context id, so the
 * page's frames draw in the shell window too. The class and its contextId
 * accessors are looked up at run time: if a macOS release drops them, the
 * mirror reports layer_host_class_missing and pages keep their own shareable
 * windows. */

static Class host_class(void) {
  static Class cls;
  static int looked;
  if (!looked) {
    looked = 1;
    Class c = NSClassFromString(@"CALayerHost");
    if (c && [c instancesRespondToSelector:@selector(contextId)] &&
        [c instancesRespondToSelector:@selector(setContextId:)]) cls = c;
  }
  return cls;
}

uint32_t shim_mac_layer_host_context(CALayer* host) {
  if (!host || !host_class() || ![host isKindOfClass:host_class()]) return 0;
  return ((uint32_t (*)(id, SEL))objc_msgSend)(host, @selector(contextId));
}

void shim_mac_layer_host_set_context(CALayer* host, uint32_t context) {
  if (!host || !host_class() || ![host isKindOfClass:host_class()]) return;
  ((void (*)(id, SEL, uint32_t))objc_msgSend)(host, @selector(setContextId:), context);
}

CALayer* shim_mac_layer_host_create(uint32_t context, const char** cause) {
  Class cls = host_class();
  if (!cls) { *cause = "layer_host_class_missing"; return nil; }
  CALayer* host = [[cls alloc] init];
  if (!host) { *cause = "layer_host_allocation_failed"; return nil; }
  /* As DisplayCALayerTree: the remote tree is drawn from the origin. */
  host.anchorPoint = CGPointZero;
  host.position = CGPointZero;
  host.autoresizingMask = kCALayerMaxXMargin | kCALayerMaxYMargin;
  shim_mac_layer_host_set_context(host, context);
  if (shim_mac_layer_host_context(host) != context) {
    [host release];
    *cause = "layer_host_context_not_applied";
    return nil;
  }
  return host;
}

static NSView* view_named(NSView* v, const char* name, int depth) {
  if (!v || depth > 12 || [v isHidden]) return nil;
  if (strstr(class_getName([v class]), name)) return v;
  for (NSView* s in [v subviews]) {
    NSView* found = view_named(s, name, depth + 1);
    if (found) return found;
  }
  return nil;
}

static CALayer* find_host(CALayer* layer, int depth) {
  if (!layer || depth > 6) return nil;
  if ([layer isKindOfClass:host_class()]) return layer;
  for (CALayer* s in [layer sublayers]) {
    CALayer* found = find_host(s, depth + 1);
    if (found) return found;
  }
  return nil;
}

/* Views-hosted web contents are composited into their window's compositor
 * (BrowserCompositorMac UseParentLayerCompositor), whose output is the host
 * under the window's ViewsCompositorSuperview (native_widget_ns_window_
 * bridge.mm). A page window holds only its BrowserView, so that host is the
 * page. A render widget with its own compositor (own host) is the fallback.
 * Witnessed 2026-11-06 12:53: the render widget's own layer had no host. */
uint32_t shim_mac_layer_host_page_context(NSWindow* page_window, const char** cause) {
  if (!host_class()) { *cause = "layer_host_class_missing"; return 0; }
  NSView* content = [page_window contentView];
  NSView* compositor = view_named(content, "ViewsCompositorSuperview", 0);
  CALayer* host = compositor ? find_host([compositor layer], 0) : nil;
  const char* source = "window_compositor";
  if (!host) {
    NSView* rwhv = view_named(content, "RenderWidgetHostViewCocoa", 0);
    host = rwhv ? find_host([rwhv layer], 0) : nil;
    source = "render_widget";
    if (!host) {
      *cause = !compositor ? "window_compositor_view_missing"
             : "no_layer_host_in_window_compositor_or_render_widget"; /* software frames */
      return 0;
    }
  }
  uint32_t context = shim_mac_layer_host_context(host);
  *cause = context ? source : "layer_host_has_no_context"; /* the source on success */
  return context;
}

/* One line naming the page window's views and their layers (class, depth 3),
 * so a missing host can be diagnosed from the log. */
static void describe_layer(CALayer* l, int depth, char* buf, size_t n, size_t* used) {
  if (!l || depth > 3 || *used >= n - 48) return;
  int w = snprintf(buf + *used, n - *used, "%s%s%s", depth ? "<" : "", class_getName([l class]),
                   [l contents] ? "(contents)" : "");
  if (w > 0) *used += (size_t)w;
  for (CALayer* s in [l sublayers]) describe_layer(s, depth + 1, buf, n, used);
  if (depth && *used < n - 2) buf[(*used)++] = '>', buf[*used] = 0;
}

void shim_mac_layer_host_describe(NSWindow* page_window, char* buf, size_t n) {
  size_t used = 0;
  buf[0] = 0;
  for (NSView* v in [[page_window contentView] subviews]) {
    if (used >= n - 64) break;
    int w = snprintf(buf + used, n - used, " [%s%s layer=", class_getName([v class]),
                     [v isHidden] ? " hidden" : "");
    if (w > 0) used += (size_t)w;
    describe_layer([v layer], 0, buf, n, &used);
    if (used < n - 2) buf[used++] = ']', buf[used] = 0;
  }
}
