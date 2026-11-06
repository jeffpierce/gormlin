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

static NSView* render_widget_view(NSView* v, int depth) {
  if (!v || depth > 12 || [v isHidden]) return nil;
  if (strstr(class_getName([v class]), "RenderWidgetHostViewCocoa")) return v;
  for (NSView* s in [v subviews]) {
    NSView* found = render_widget_view(s, depth + 1);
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

/* The page's web contents draw through the render widget view's host; the
 * Views compositor's own host (window chrome, empty for a page) is skipped. */
uint32_t shim_mac_layer_host_page_context(NSWindow* page_window, const char** cause) {
  if (!host_class()) { *cause = "layer_host_class_missing"; return 0; }
  NSView* rwhv = render_widget_view([page_window contentView], 0);
  if (!rwhv) { *cause = "render_widget_view_missing"; return 0; }
  CALayer* host = find_host([rwhv layer], 0);
  if (!host) { *cause = "render_widget_has_no_layer_host"; return 0; } /* software frames */
  uint32_t context = shim_mac_layer_host_context(host);
  if (!context) *cause = "render_widget_layer_host_has_no_context";
  return context;
}
